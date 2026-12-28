package appdata

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

const (
	// WebSQLPreviewMaxRows 网页管理台 SQL 查询预览允许返回的最大行数（硬上限 50，超过强制改写为 50）。
	WebSQLPreviewMaxRows = 50
)

type sqlTokenKind int

const (
	tokWord sqlTokenKind = iota
	tokNumber
	tokParam
	tokLParen
	tokRParen
	tokSemicolon
	tokOther
)

type sqlToken struct {
	kind  sqlTokenKind
	text  string
	upper string
	start int
	end   int
	depth int // 该 token 出现时的括号嵌套深度（0 表示最外层主查询）
}

// SQLQueryPreviewByApp 专供网页管理台 SQL 预览使用：
//  1. 对最外层只读查询自动将超限 LIMIT / FETCH FIRST 强制改写为 maxRows（默认 50），未写 LIMIT 时自动追加 LIMIT 50；
//  2. 若最外层使用参数化 LIMIT $N 且对应参数值 > maxRows，在执行副本中强制封顶为 maxRows；
//  3. 执行层同时传入 maxRows 硬截断扫描行数，确保即便是 RETURNING 等写语句也不会把海量结果拉爆后端与浏览器。
func (s *Service) SQLQueryPreviewByApp(ctx context.Context, appRec *entity.Apps, rawSQL string, params []any, maxRows int) (*v1.SQLQueryRes, error) {
	if maxRows <= 0 || maxRows > WebSQLPreviewMaxRows {
		maxRows = WebSQLPreviewMaxRows
	}
	rewrittenSQL, safeParams, clamped := ClampPreviewSQLLimit(rawSQL, params, maxRows)
	results, err := s.sqlBatchByAppWithMaxRows(ctx, appRec, []v1.SQLBatchStatement{{
		Sql:    rewrittenSQL,
		Params: safeParams,
	}}, maxRows)
	if err != nil {
		return nil, err
	}
	res := results[0]
	if clamped && len(res.Rows) >= maxRows {
		res.Truncated = true
	}
	return &res, nil
}

// ClampPreviewSQLLimit 词法级解析单条 SQL 并在最外层强制收口最大返回行数（maxLimit，如 50）：
//   - 完整跳过单/双引号字面量、美元符引用块与单行/块注释，仅检查括号深度为 0 的顶层子句；
//   - 仅对纯只读结果集查询（SELECT / WITH / VALUES / TABLE，不含写关键字）改写或追加 LIMIT；
//   - 绝不修改 INSERT / UPDATE / DELETE / CREATE / ALTER / DROP / EXPLAIN / SHOW 等非查询语句。
func ClampPreviewSQLLimit(rawSQL string, params []any, maxLimit int) (rewritten string, safeParams []any, clamped bool) {
	if maxLimit <= 0 {
		maxLimit = WebSQLPreviewMaxRows
	}
	safeParams = params
	trimmed := strings.TrimSpace(rawSQL)
	if trimmed == "" {
		return rawSQL, safeParams, false
	}

	stripped := strings.TrimSpace(stripSQLLiteralsAndComments(trimmed))
	stripped = strings.TrimRight(stripped, "; \t\r\n")
	if !isClampablePreviewQuery(stripped) {
		return rawSQL, safeParams, false
	}

	tokens := tokenizeSQL(trimmed)
	if len(tokens) == 0 {
		return rawSQL, safeParams, false
	}

	// 仅在最外层（depth == 0）扫描 LIMIT / FETCH 子句；记录最后一个顶层 LIMIT/FETCH 位置
	lastLimitIdx := -1
	lastFetchIdx := -1
	trailingSemiStart := -1
	for i, tk := range tokens {
		if tk.depth != 0 {
			continue
		}
		if tk.kind == tokSemicolon {
			trailingSemiStart = tk.start
			continue
		}
		if tk.kind == tokWord {
			switch tk.upper {
			case "LIMIT":
				lastLimitIdx = i
			case "FETCH":
				lastFetchIdx = i
			}
		}
	}

	// 1. 最外层存在 LIMIT 子句
	if lastLimitIdx >= 0 && lastLimitIdx+1 < len(tokens) {
		valTok := tokens[lastLimitIdx+1]
		if valTok.depth == 0 {
			// LIMIT <数字>
			if valTok.kind == tokNumber {
				n, err := strconv.ParseInt(valTok.text, 10, 64)
				if err != nil || n > int64(maxLimit) || n < 0 {
					rewritten = trimmed[:valTok.start] + strconv.Itoa(maxLimit) + trimmed[valTok.end:]
					return rewritten, safeParams, true
				}
				return rawSQL, safeParams, false
			}
			// LIMIT ALL
			if valTok.kind == tokWord && valTok.upper == "ALL" {
				rewritten = trimmed[:valTok.start] + strconv.Itoa(maxLimit) + trimmed[valTok.end:]
				return rewritten, safeParams, true
			}
			// LIMIT $N（参数化 LIMIT）
			if valTok.kind == tokParam {
				if idx, err := strconv.Atoi(strings.TrimPrefix(valTok.text, "$")); err == nil && idx >= 1 && idx <= len(params) {
					if pVal, ok := asInt64Param(params[idx-1]); ok && (pVal > int64(maxLimit) || pVal < 0) {
						cloned := make([]any, len(params))
						copy(cloned, params)
						cloned[idx-1] = maxLimit
						return rawSQL, cloned, true
					}
				}
				return rawSQL, safeParams, false
			}
			// 其他复杂表达式（如 LIMIT 100+50）：直接用顶层数字或交由执行层 maxRows 硬截断
			return rawSQL, safeParams, false
		}
	}

	// 2. 最外层存在 FETCH FIRST|NEXT <N> ROW|ROWS ONLY
	if lastFetchIdx >= 0 {
		for j := lastFetchIdx + 1; j < len(tokens) && j <= lastFetchIdx+3; j++ {
			if tokens[j].depth != 0 {
				break
			}
			if tokens[j].kind == tokNumber {
				n, err := strconv.ParseInt(tokens[j].text, 10, 64)
				if err != nil || n > int64(maxLimit) || n < 0 {
					rewritten = trimmed[:tokens[j].start] + strconv.Itoa(maxLimit) + trimmed[tokens[j].end:]
					return rewritten, safeParams, true
				}
				return rawSQL, safeParams, false
			}
			if tokens[j].kind == tokParam {
				if idx, err := strconv.Atoi(strings.TrimPrefix(tokens[j].text, "$")); err == nil && idx >= 1 && idx <= len(params) {
					if pVal, ok := asInt64Param(params[idx-1]); ok && (pVal > int64(maxLimit) || pVal < 0) {
						cloned := make([]any, len(params))
						copy(cloned, params)
						cloned[idx-1] = maxLimit
						return rawSQL, cloned, true
					}
				}
				return rawSQL, safeParams, false
			}
		}
		// FETCH FIRST ROW ONLY（省略数量即 1 行，无需改写）
		return rawSQL, safeParams, false
	}

	// 3. 最外层完全未写 LIMIT / FETCH：自动在末尾（分号前）追加 LIMIT 50
	insertPos := len(trimmed)
	if trailingSemiStart >= 0 {
		insertPos = trailingSemiStart
	}
	before := strings.TrimRight(trimmed[:insertPos], " \t\r\n")
	after := trimmed[insertPos:]
	rewritten = fmt.Sprintf("%s LIMIT %d%s", before, maxLimit, after)
	return rewritten, safeParams, true
}

func isClampablePreviewQuery(strippedSQL string) bool {
	upper := strings.ToUpper(strings.TrimSpace(strippedSQL))
	if upper == "" {
		return false
	}
	hasQueryPrefix := false
	for _, prefix := range []string{"SELECT", "WITH", "VALUES", "TABLE"} {
		if upper == prefix ||
			strings.HasPrefix(upper, prefix+" ") ||
			strings.HasPrefix(upper, prefix+"\n") ||
			strings.HasPrefix(upper, prefix+"\t") ||
			strings.HasPrefix(upper, prefix+"(") {
			hasQueryPrefix = true
			break
		}
	}
	if !hasQueryPrefix {
		return false
	}
	return !writeKeywordRe.MatchString(strippedSQL)
}

func asInt64Param(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

// tokenizeSQL 对 SQL 做词法切分，精确跳过注释与字符串字面量并保留原始字节区间与括号嵌套深度。
func tokenizeSQL(s string) []sqlToken {
	n := len(s)
	out := make([]sqlToken, 0, 32)
	depth := 0
	for i := 0; i < n; {
		ch := s[i]
		// 空白
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		// 单行注释 --
		if ch == '-' && i+1 < n && s[i+1] == '-' {
			i += 2
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		// 块注释 /* ... */
		if ch == '/' && i+1 < n && s[i+1] == '*' {
			i += 2
			for i+1 < n && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
			continue
		}
		// 单引号字面量 '...'
		if ch == '\'' {
			i++
			for i < n {
				if s[i] == '\'' {
					if i+1 < n && s[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		// 双引号标识符 "..."
		if ch == '"' {
			i++
			for i < n {
				if s[i] == '"' {
					if i+1 < n && s[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		// 美元符引用 $tag$...$tag$ 或位置参数 $1
		if ch == '$' {
			if i+1 < n && s[i+1] >= '0' && s[i+1] <= '9' {
				start := i
				i++
				for i < n && s[i] >= '0' && s[i] <= '9' {
					i++
				}
				txt := s[start:i]
				out = append(out, sqlToken{kind: tokParam, text: txt, upper: txt, start: start, end: i, depth: depth})
				continue
			}
			tagEnd := i + 1
			for tagEnd < n && (isIdentChar(s[tagEnd]) || s[tagEnd] == '_') {
				tagEnd++
			}
			if tagEnd < n && s[tagEnd] == '$' {
				tag := s[i : tagEnd+1]
				closeIdx := strings.Index(s[tagEnd+1:], tag)
				if closeIdx >= 0 {
					i = tagEnd + 1 + closeIdx + len(tag)
					continue
				}
			}
		}
		if ch == '(' {
			out = append(out, sqlToken{kind: tokLParen, text: "(", upper: "(", start: i, end: i + 1, depth: depth})
			depth++
			i++
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			out = append(out, sqlToken{kind: tokRParen, text: ")", upper: ")", start: i, end: i + 1, depth: depth})
			i++
			continue
		}
		if ch == ';' {
			out = append(out, sqlToken{kind: tokSemicolon, text: ";", upper: ";", start: i, end: i + 1, depth: depth})
			i++
			continue
		}
		if ch >= '0' && ch <= '9' {
			start := i
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
			txt := s[start:i]
			out = append(out, sqlToken{kind: tokNumber, text: txt, upper: txt, start: start, end: i, depth: depth})
			continue
		}
		if isWordStart(ch) {
			start := i
			for i < n && isIdentChar(s[i]) {
				i++
			}
			txt := s[start:i]
			out = append(out, sqlToken{kind: tokWord, text: txt, upper: strings.ToUpper(txt), start: start, end: i, depth: depth})
			continue
		}
		out = append(out, sqlToken{kind: tokOther, text: s[i : i+1], upper: s[i : i+1], start: i, end: i + 1, depth: depth})
		i++
	}
	return out
}

func isWordStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentChar(b byte) bool {
	return isWordStart(b) || (b >= '0' && b <= '9')
}
