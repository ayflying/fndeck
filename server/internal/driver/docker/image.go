package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/errfmt"
)

// normalizeImageRef 补齐缺失的镜像标签：Docker Engine /images/create 若不带 tag 会拉取整个仓库的全部历史标签，
// 极易超时写爆磁盘；对于未显式指定 :tag 或 @digest 的镜像引用自动补齐 :latest。
func normalizeImageRef(raw string) string {
	ref := strings.TrimSpace(raw)
	if ref == "" || strings.Contains(ref, "@") {
		return ref
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon <= lastSlash {
		return ref + ":latest"
	}
	return ref
}

// ensureImage 检查宿主机本地是否已存在目标镜像；若不存在则自动向 Docker Engine 发起拉取并完整消费进度流。
func (d *Driver) ensureImage(ctx context.Context, imageRef string) (bool, error) {
	return d.ensureImageWithPolicy(ctx, imageRef, false)
}

// ensureImageWithPolicy 根据拉取策略确保目标镜像就绪：
//  1. 统一服务于云函数运行时镜像（node/bun/python）、自定义 OCI 镜像与托管数据容器镜像，避免新接入算力节点首推报 "No such image"；
//  2. 自动规范化未带标签的镜像名（补齐 :latest），防止 Docker API 拉取全量历史标签导致超时；
//  3. 当 pullAlways=true 且镜像引用非固定 digest（@sha256:...）时，主动向仓库拉取最新镜像清单，
//     避免同名标签（如 :latest）更新时沿用本地旧缓存而未真正升级；
//  4. Docker Engine /images/create 接口以 NDJSON 流式返回进度，必须完整读到 EOF 且逐行检查 error/errorDetail，
//     避免因提前截断连接导致拉取中断，或把 HTTP 200 流内错误误判为拉取成功。
func (d *Driver) ensureImageWithPolicy(ctx context.Context, imageRef string, pullAlways bool) (bool, error) {
	ref := normalizeImageRef(imageRef)
	if ref == "" {
		return false, gerror.New("目标容器镜像地址不能为空")
	}

	// 非强制拉取模式（或固定不可变 digest 镜像）：优先命中本地缓存，加速热加载与回滚
	if !pullAlways || strings.Contains(ref, "@") {
		code, _, err := d.dockerJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil)
		if err == nil && code == http.StatusOK {
			return false, nil
		}
	}

	pullCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	pullClient := &http.Client{
		Transport: d.httpClient.Transport,
		Timeout:   180 * time.Second,
	}

	req, err := http.NewRequestWithContext(pullCtx, http.MethodPost, d.apiBase+"/images/create?fromImage="+url.QueryEscape(ref), nil)
	if err != nil {
		return false, err
	}
	resp, err := pullClient.Do(req)
	if err != nil {
		return false, gerror.Wrapf(err, "拉取镜像 %s 失败", ref)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		return false, gerror.Newf("拉取镜像 %s 失败：%s", ref, errfmt.ExtractDockerMessage(body))
	}

	// 完整消费 NDJSON 拉取进度流，捕捉 HTTP 200 响应体内的流式错误（如 manifest unknown / pull access denied）
	if streamErr := drainDockerPullStream(resp.Body); streamErr != nil {
		return false, gerror.Newf("拉取镜像 %s 失败：%s", ref, errfmt.FriendlyText(streamErr.Error()))
	}

	// 复核镜像已真实落盘到本地 Docker 存储
	checkCode, _, err := d.dockerJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil)
	if err != nil || checkCode != http.StatusOK {
		return false, gerror.Newf("拉取镜像 %s 后本地校验未就绪（HTTP %d）", ref, checkCode)
	}
	return true, nil
}

func drainDockerPullStream(r io.Reader) error {
	scanner := bufio.NewScanner(r)
	// 单行进度 JSON 通常很小，放宽至 1MB 防止长错误栈截断
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var firstErr string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var evt struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal([]byte(line), &evt) == nil {
			if msg := strings.TrimSpace(evt.Error); msg != "" && firstErr == "" {
				firstErr = msg
			} else if msg := strings.TrimSpace(evt.ErrorDetail.Message); msg != "" && firstErr == "" {
				firstErr = msg
			}
		}
	}
	if firstErr != "" {
		return gerror.New(firstErr)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}
