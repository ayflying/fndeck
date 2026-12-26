package middleware

import (
	"mime"
	"net/http"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/errfmt"
)

// HandlerResponse 平台统一 REST 响应包装中间件（替代默认英文直出中间件）：
// 1. 保持 GoFrame 标准 {code, message, data} 响应结构不变；
// 2. 统一通过 errfmt.Friendly 将底层英文报错、Docker JSON、网络/数据库栈与校验英文语转换为清晰易懂的中文提示，
//    同时在服务端日志中保留原始完整错误供排障。
func (s *Service) HandlerResponse(r *ghttp.Request) {
	r.Middleware.Next()

	// 若业务处理器已自行写出响应（如文件下载、SSE 日志流、自定义错误写回），不重复覆盖
	if r.Response.BufferLength() > 0 || r.Response.Writer.BytesWritten() > 0 {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Response.Header().Get("Content-Type"))
	if mediaType == "text/event-stream" || mediaType == "application/octet-stream" {
		return
	}

	var (
		msg  string
		err  = r.GetError()
		res  = r.GetHandlerResponse()
		code = gerror.Code(err)
	)
	if err != nil {
		if code == gcode.CodeNil {
			code = gcode.CodeInternalError
		}
		// 冲突错误（如 KV 租约锁已被占用或 CAS 版本不匹配）同步写出 HTTP 409 状态码便于客户端识别
		// 注意：GoFrame WriteStatus 会顺带向响应体写入状态文本（如 "Conflict"）破坏 JSON，必须使用 WriteHeader 只设状态码！
		if code.Code() == http.StatusConflict {
			r.Response.WriteHeader(http.StatusConflict)
		}
		// 服务端保留原始报错方便排查，前端仅返回翻译整理后的中文提示
		if code == gcode.CodeInternalError {
			g.Log().Warningf(r.Context(), "API 内部异常 [%s %s]: %v", r.Method, r.URL.Path, err)
		}
		msg = errfmt.Friendly(err)
	} else {
		if r.Response.Status > 0 && r.Response.Status != http.StatusOK {
			switch r.Response.Status {
			case http.StatusNotFound:
				code = gcode.CodeNotFound
				msg = "请求的接口或资源不存在"
			case http.StatusForbidden:
				code = gcode.CodeNotAuthorized
				msg = "当前账号无权执行此操作"
			case http.StatusUnauthorized:
				code = gcode.CodeNotAuthorized
				msg = "登录已失效或缺少有效访问令牌，请重新登录"
			default:
				code = gcode.CodeUnknown
				msg = http.StatusText(r.Response.Status)
			}
		} else {
			code = gcode.CodeOK
		}
	}

	r.Response.WriteJson(ghttp.DefaultHandlerResponse{
		Code:    code.Code(),
		Message: msg,
		Data:    res,
	})
}
