package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

// ReleaseFiles 仅允许从已授权应用的版本记录中取得归档路径，避免跨应用读取源码。
func (s *Service) ReleaseFiles(ctx context.Context, req *v1.ReleaseFilesReq) (*v1.ReleaseFilesRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var rel *entity.AppReleases
	if err := dao.AppReleases.Ctx(ctx).Where(do.AppReleases{AppId: appRec.Id, Id: req.Release}).Scan(&rel); err != nil {
		return nil, gerror.Wrap(err, "查询代码发布版本失败")
	}
	if rel == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "未找到该应用的发布版本")
	}
	if appRec.Mode != consts.AppModeCode || rel.Mode != consts.AppModeCode || rel.ArtifactPath == "" {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该版本没有可读取的代码归档")
	}
	files, err := s.readReleaseFiles(rel.ArtifactPath)
	if err != nil {
		return nil, err
	}
	return &v1.ReleaseFilesRes{Release: toReleaseItem(rel), Files: files}, nil
}

func (s *Service) readReleaseFiles(path string) ([]v1.ReleaseFile, error) {
	raw, err := s.artifactSvc.ReadBundle(path)
	if err != nil {
		return nil, gerror.Wrap(err, "读取版本代码归档失败")
	}
	// 正式归档在发布时已规范化路径，不能再次剥离入口所在的顶层目录。
	entries, err := artifact.ExtractArchiveFiles(raw, false, "")
	if err != nil {
		return nil, gerror.Wrap(err, "解包版本代码归档失败")
	}
	files := make([]v1.ReleaseFile, 0, len(entries))
	for name, data := range entries {
		// 兼容历史旧版归档：若早期因未解码 base64: 前缀导致归档内直接存成了字面量 "base64:<合法内容>"，
		// 读取展示时自动还原真实字节（文本显示原文，二进制正确标记 Binary: true）。
		if bytes.HasPrefix(data, []byte("base64:")) {
			payload := strings.TrimSpace(string(bytes.TrimPrefix(data, []byte("base64:"))))
			if payload != "" {
				if decoded, decErr := base64.StdEncoding.DecodeString(payload); decErr == nil {
					data = decoded
				}
			}
		}
		file := v1.ReleaseFile{Path: name, Size: len(data), Binary: bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)}
		if file.Binary {
			file.Content = base64.StdEncoding.EncodeToString(data)
		} else {
			file.Content = string(data)
		}
		files = append(files, file)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}
