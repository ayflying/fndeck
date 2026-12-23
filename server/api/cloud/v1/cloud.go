package v1

import (
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

// ==================== 应用级云存储管理 ====================

// ListAppFilesReq 按前缀列出应用云存储文件及总占用体积。
type ListAppFilesReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/files" method:"get" tags:"应用云存储" summary:"列举应用云存储文件"`
	Ws     string `in:"path"  v:"required"                dc:"工作空间 slug"`
	App    string `in:"path"  v:"required"                dc:"应用 slug"`
	Prefix string `in:"query" json:"prefix"               dc:"可选路径前缀"`
	Limit  int    `in:"query" json:"limit" d:"200" v:"min:1|max:500" dc:"返回数量上限"`
}

// ListAppFilesRes 应用云存储文件列表响应。
type ListAppFilesRes struct {
	Items      []appstorage.FileItemView `json:"items"`
	TotalCount int                       `json:"total_count"`
	TotalBytes int64                     `json:"total_bytes"`
}

// PrepareUploadReq 为 Web 控制台大文件/压缩包分片上传签发短效一次性上传凭证（复用 /internal/deploy-uploads/:uploadId）。
type PrepareUploadReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/uploads/prepare" method:"post" tags:"应用云存储" summary:"签发大文件/压缩包分片上传凭证"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
	Target string `json:"target" v:"required|in:code,static,file" dc:"上传目标：code（代码压缩包）、static（静态构建包）或 file（普通大文件）"`
}

// PrepareUploadRes 短效分片上传凭证响应。
type PrepareUploadRes struct {
	UploadId              string `json:"upload_id"`
	UploadUrl             string `json:"upload_url"`
	AppId                 int64  `json:"app_id"`
	Target                string `json:"target"`
	RecommendedChunkBytes int    `json:"recommended_chunk_bytes"`
	MaxPartBytes          int    `json:"max_part_bytes"`
	MaxTotalBytes         int    `json:"max_total_bytes"`
	ExpiresAt             string `json:"expires_at"`
}

// UploadAppFileReq 上传或覆盖应用云存储文件（支持纯文本、base64 或大文件分片 upload_id）。
type UploadAppFileReq struct {
	g.Meta        `path:"/workspaces/{ws}/apps/{app}/files" method:"post" tags:"应用云存储" summary:"上传应用云存储文件"`
	Ws            string `in:"path" v:"required"               dc:"工作空间 slug"`
	App           string `in:"path" v:"required"               dc:"应用 slug"`
	FilePath      string `json:"file_path"      v:"required|max-length:400" dc:"应用内目标路径（如 images/a.png）"`
	UploadId      string `json:"upload_id"                     dc:"可选：通过分片上传（target=file）完成后的临时凭证 ID"`
	ContentBase64 string `json:"content_base64"                dc:"文件内容 Base64 编码（小二进制文件）"`
	ContentText   string `json:"content_text"                  dc:"纯文本文件内容（未传 upload_id 与 content_base64 时使用）"`
	ContentType   string `json:"content_type"   v:"max-length:128" dc:"可选 MIME 类型（留空自动探测）"`
	IsPublic      bool   `json:"is_public"                     dc:"是否允许免鉴权公开直链访问"`
}

// UploadAppFileRes 上传应用云存储文件响应。
type UploadAppFileRes struct {
	File appstorage.FileItemView `json:"file"`
}

type ReadTextFileReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}/files/text" method:"get" tags:"应用云存储" summary:"读取文本文件"`
	Ws       string `in:"path" v:"required"`
	App      string `in:"path" v:"required"`
	FilePath string `in:"query" json:"file_path" v:"required|max-length:400"`
}
type ReadTextFileRes struct {
	File    appstorage.FileItemView `json:"file"`
	Content string                  `json:"content"`
}
type SaveTextFileReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/files/text" method:"put" tags:"应用云存储" summary:"保存文本文件"`
	Ws          string `in:"path" v:"required"`
	App         string `in:"path" v:"required"`
	FilePath    string `json:"file_path" v:"required|max-length:400"`
	Content     string `json:"content"`
	ContentType string `json:"content_type" v:"max-length:128"`
	IsPublic    bool   `json:"is_public"`
}
type SaveTextFileRes struct {
	File appstorage.FileItemView `json:"file"`
}
type CreateTextFileReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/files/text" method:"post" tags:"应用云存储" summary:"创建文本文件"`
	Ws          string `in:"path" v:"required"`
	App         string `in:"path" v:"required"`
	FilePath    string `json:"file_path" v:"required|max-length:400"`
	ContentType string `json:"content_type" v:"max-length:128"`
	IsPublic    bool   `json:"is_public"`
}
type CreateTextFileRes struct {
	File appstorage.FileItemView `json:"file"`
}
type RenameAppFileReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/files/rename" method:"post" tags:"应用云存储" summary:"重命名文件"`
	Ws          string `in:"path" v:"required"`
	App         string `in:"path" v:"required"`
	FilePath    string `json:"file_path" v:"required|max-length:400"`
	NewFilePath string `json:"new_file_path" v:"required|max-length:400"`
}
type RenameAppFileRes struct {
	File appstorage.FileItemView `json:"file"`
}

// UpdateAppFileVisibilityReq 切换应用云存储文件的公开/私有访问属性。
type UpdateAppFileVisibilityReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}/files/visibility" method:"patch" tags:"应用云存储" summary:"切换文件公开直链状态"`
	Ws       string `in:"path" v:"required" dc:"工作空间 slug"`
	App      string `in:"path" v:"required" dc:"应用 slug"`
	FilePath string `json:"file_path" v:"required|max-length:400" dc:"目标文件路径"`
	IsPublic bool   `json:"is_public" dc:"是否公开"`
}

// UpdateAppFileVisibilityRes 切换文件公开属性响应。
type UpdateAppFileVisibilityRes struct {
	File appstorage.FileItemView `json:"file"`
}

// SignAppFileReq 为应用云存储文件签发短期免鉴权直链。
type SignAppFileReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}/files/sign" method:"post" tags:"应用云存储" summary:"生成文件短期签名直链"`
	Ws       string `in:"path" v:"required" dc:"工作空间 slug"`
	App      string `in:"path" v:"required" dc:"应用 slug"`
	FilePath string `json:"file_path"   v:"required|max-length:400" dc:"目标文件路径"`
	TTLSec   int    `json:"ttl_seconds" v:"min:0|max:604800" d:"3600" dc:"有效期秒数（默认 3600）"`
}

// SignAppFileRes 文件签名直链响应。
type SignAppFileRes struct {
	SignedURL   string `json:"signed_url"`
	ExpiresUnix int64  `json:"expires_unix"`
}

// DeleteAppFileReq 删除指定应用云存储文件。
type DeleteAppFileReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}/files" method:"delete" tags:"应用云存储" summary:"删除应用云存储文件"`
	Ws       string `in:"path"  v:"required" dc:"工作空间 slug"`
	App      string `in:"path"  v:"required" dc:"应用 slug"`
	FilePath string `in:"query" json:"file_path" v:"required|max-length:400" dc:"目标文件路径"`
}

// DeleteAppFileRes 删除云存储文件响应。
type DeleteAppFileRes struct {
	Deleted bool `json:"deleted"`
}

// ==================== 前端静态网页托管管理 ====================

// ListStaticVersionsReq 查询应用的静态托管版本列表及当前生效文件清单。
type ListStaticVersionsReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/static" method:"get" tags:"静态网页托管" summary:"获取静态托管版本与文件清单"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ListStaticVersionsRes 静态托管版本列表响应。
type ListStaticVersionsRes struct {
	Versions []staticsite.SiteVersionView `json:"versions"`
}

// DeployStaticFilesReq 通过文件映射部署前端静态网页版本。
type DeployStaticFilesReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/static/files" method:"post" tags:"静态网页托管" summary:"通过文件映射部署静态站点"`
	Ws          string            `in:"path" v:"required" dc:"工作空间 slug"`
	App         string            `in:"path" v:"required" dc:"应用 slug"`
	Files       map[string]string `json:"files"        v:"required" dc:"相对路径到文本或 base64: 内容映射"`
	SpaFallback bool              `json:"spa_fallback" d:"true"     dc:"未命中路径是否回退至 index.html"`
	Note        string            `json:"note"         v:"max-length:255" dc:"发布备注"`
}

// DeployStaticFilesRes 静态站点发布响应。
type DeployStaticFilesRes struct {
	Version staticsite.SiteVersionView `json:"version"`
}

// DeployStaticZipReq 通过 Base64 压缩包或大包分片 upload_id（支持 .zip 与 .tar.gz）部署前端构建产物。
type DeployStaticZipReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/static/zip" method:"post" tags:"静态网页托管" summary:"通过压缩包部署静态站点"`
	Ws          string `in:"path" v:"required" dc:"工作空间 slug"`
	App         string `in:"path" v:"required" dc:"应用 slug"`
	ZipBase64   string `json:"zip_base64"                dc:"zip 归档 Base64 内容（与 upload_id 二选一）"`
	UploadId    string `json:"upload_id"                 dc:"可选：通过分片上传（target=static）完成后的临时凭证 ID（支持 .zip / .tar.gz）"`
	SpaFallback bool   `json:"spa_fallback" d:"true"     dc:"未命中路径是否回退至 index.html"`
	Note        string `json:"note"         v:"max-length:255" dc:"发布备注"`
}

// DeployStaticZipRes 静态压缩包发布响应。
type DeployStaticZipRes struct {
	Version staticsite.SiteVersionView `json:"version"`
}

// ActivateStaticVersionReq 切换/回滚至指定静态版本或更新 SPA 回退配置。
type ActivateStaticVersionReq struct {
	g.Meta      `path:"/workspaces/{ws}/apps/{app}/static/activate" method:"post" tags:"静态网页托管" summary:"切换或回滚静态托管版本"`
	Ws          string `in:"path" v:"required" dc:"工作空间 slug"`
	App         string `in:"path" v:"required" dc:"应用 slug"`
	VersionId   int64  `json:"version_id"   v:"required|min:1" dc:"目标静态版本 ID"`
	SpaFallback *bool  `json:"spa_fallback" dc:"可选：同步更新 SPA 回退开关"`
}

// ActivateStaticVersionRes 切换静态版本响应。
type ActivateStaticVersionRes struct {
	Version staticsite.SiteVersionView `json:"version"`
}

// ClearStaticSiteReq 清空应用的静态托管版本。
type ClearStaticSiteReq struct {
	g.Meta `path:"/workspaces/{ws}/apps/{app}/static" method:"delete" tags:"静态网页托管" summary:"清空应用静态托管"`
	Ws     string `in:"path" v:"required" dc:"工作空间 slug"`
	App    string `in:"path" v:"required" dc:"应用 slug"`
}

// ClearStaticSiteRes 清空静态托管响应。
type ClearStaticSiteRes struct {
	Cleared bool `json:"cleared"`
}

// ReadStaticFileReq 读取当前生效静态版本中单个文件的内容（用于在线黑底编辑器查看与修改）。
type ReadStaticFileReq struct {
	g.Meta   `path:"/workspaces/{ws}/apps/{app}/static/file" method:"get" tags:"静态网页托管" summary:"读取生效静态站点单文件内容"`
	Ws       string `in:"path"  v:"required"                dc:"工作空间 slug"`
	App      string `in:"path"  v:"required"                dc:"应用 slug"`
	FilePath string `in:"query" json:"file_path" v:"required|max-length:400" dc:"静态文件相对路径"`
}

// ReadStaticFileRes 读取生效静态站点单文件内容响应。
type ReadStaticFileRes struct {
	File staticsite.StaticFileContentView `json:"file"`
}

// PatchStaticFilesReq 基于当前生效静态目录执行增量文件编辑、上传（含大文件分片 upload_id）、重命名或删除。
type PatchStaticFilesReq struct {
	g.Meta        `path:"/workspaces/{ws}/apps/{app}/static/patch" method:"post" tags:"静态网页托管" summary:"增量编辑静态站点文件并发布"`
	Ws            string                      `in:"path" v:"required" dc:"工作空间 slug"`
	App           string                      `in:"path" v:"required" dc:"应用 slug"`
	Upsert        map[string]string           `json:"upsert"          dc:"新增或覆盖文件映射（文本原文或 base64: 前缀二进制）"`
	UpsertUploads map[string]string           `json:"upsert_uploads"  dc:"可选：通过分片上传（target=file）完成的大文件映射（相对路径 -> upload_id）"`
	Delete        []string                    `json:"delete"          dc:"删除的文件或目录路径列表"`
	Rename        []staticsite.StaticRenameOp `json:"rename"          dc:"重命名的文件或目录列表"`
	Note          string                      `json:"note" v:"max-length:255" dc:"可选发布备注"`
}

// PatchStaticFilesRes 增量编辑静态站点响应（当所有文件均被删除时 Version 为 nil）。
type PatchStaticFilesRes struct {
	Version *staticsite.SiteVersionView `json:"version"`
}
