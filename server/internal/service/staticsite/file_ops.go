package staticsite

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
)

// StaticFileContentView 表示当前生效静态版本中单个文件的内容读取结果。
type StaticFileContentView struct {
	Path        string `json:"path"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Binary      bool   `json:"binary"`
	Content     string `json:"content"` // 文本为 UTF-8 原文，二进制为标准 Base64
}

// StaticRenameOp 表示静态文件或目录重命名操作。
type StaticRenameOp struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PatchStaticFilesInput 表示基于当前生效静态目录的增量文件变更参数。
type PatchStaticFilesInput struct {
	Upsert        map[string]string // 新增或覆盖的文件：相对路径 -> 文本原文或 base64: 前缀二进制
	UpsertUploads map[string]string // 通过分片直传（target=file）上传的大文件：相对路径 -> upload_id
	Delete        []string          // 删除的文件或目录前缀（以 "/" 结尾或精确匹配目录前缀）
	Rename        []StaticRenameOp  // 重命名的文件或目录前缀
	Note          string            // 可选发布备注
}

// ReadActiveFile 读取应用当前生效静态版本中的单个文件内容（自动区分文本原文与二进制 Base64）。
func (s *Service) ReadActiveFile(ctx context.Context, appID int64, rawPath string) (*StaticFileContentView, error) {
	cleanPath, err := appstorage.NormalizeFilePath(rawPath)
	if err != nil {
		return nil, gerror.Wrap(err, "静态文件路径不合法")
	}
	var active *entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).
		Where(do.AppStaticSites{AppId: appID, IsActive: true}).
		Scan(&active); err != nil {
		return nil, gerror.Wrap(err, "查询当前生效静态版本失败")
	}
	if active == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "当前应用尚未发布静态托管站点")
	}
	manifest := parseManifest(active.ManifestJson)
	entry, ok := manifest[cleanPath]
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotFound, "静态文件不存在")
	}
	raw, err := artifact.DefaultStore().Get(ctx, entry.StorageKey)
	if err != nil {
		return nil, gerror.Wrap(err, "读取静态文件内容失败")
	}
	isBin := bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw)
	content := string(raw)
	if isBin {
		content = base64.StdEncoding.EncodeToString(raw)
	}
	return &StaticFileContentView{
		Path:        entry.Path,
		ContentType: entry.ContentType,
		SizeBytes:   int64(len(raw)),
		Binary:      isBin,
		Content:     content,
	}, nil
}

// PatchActiveFiles 基于当前生效静态版本的 manifest 增量应用编辑/上传/重命名/删除，
// 未改动文件直接复用原底层存储键（零重复上传），自动生成新版本并秒级切换生效。
func (s *Service) PatchActiveFiles(ctx context.Context, appID, userID int64, in PatchStaticFilesInput) (*SiteVersionView, error) {
	var active *entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).
		Where(do.AppStaticSites{AppId: appID, IsActive: true}).
		Scan(&active); err != nil {
		return nil, gerror.Wrap(err, "查询当前生效静态版本失败")
	}

	manifest := make(map[string]ManifestEntry)
	spaFallback := true
	if active != nil {
		for k, v := range parseManifest(active.ManifestJson) {
			manifest[k] = v
		}
		spaFallback = active.SpaFallback
	}

	// 1. 删除指定文件或目录前缀
	for _, rawDel := range in.Delete {
		trimmed := strings.Trim(strings.TrimSpace(strings.ReplaceAll(rawDel, "\\", "/")), "/")
		if trimmed == "" {
			continue
		}
		delete(manifest, trimmed)
		dirPrefix := trimmed + "/"
		for k := range manifest {
			if strings.HasPrefix(k, dirPrefix) {
				delete(manifest, k)
			}
		}
	}

	// 2. 重命名文件或目录前缀（底层对象直接复用，仅变更逻辑路径）
	for _, op := range in.Rename {
		fromPath, err := appstorage.NormalizeFilePath(op.From)
		if err != nil {
			return nil, gerror.Wrapf(err, "原路径 %q 不合法", op.From)
		}
		toPath, err := appstorage.NormalizeFilePath(op.To)
		if err != nil {
			return nil, gerror.Wrapf(err, "目标路径 %q 不合法", op.To)
		}
		if fromPath == toPath {
			continue
		}
		if entry, ok := manifest[fromPath]; ok {
			delete(manifest, fromPath)
			entry.Path = toPath
			manifest[toPath] = entry
			continue
		}
		// 若不是单文件，则按目录前缀批量重命名
		fromDir := fromPath + "/"
		toDir := toPath + "/"
		moved := make([]string, 0)
		for k := range manifest {
			if strings.HasPrefix(k, fromDir) {
				moved = append(moved, k)
			}
		}
		for _, oldKey := range moved {
			entry := manifest[oldKey]
			delete(manifest, oldKey)
			newKey := toDir + strings.TrimPrefix(oldKey, fromDir)
			entry.Path = newKey
			manifest[newKey] = entry
		}
	}

	// 3. 计算递增版本号并为新增/修改的文件写入新对象
	var latest *entity.AppStaticSites
	_ = dao.AppStaticSites.Ctx(ctx).
		Where(do.AppStaticSites{AppId: appID}).
		OrderDesc(dao.AppStaticSites.Columns().VersionNo).
		Limit(1).
		Scan(&latest)
	nextVer := 1
	if latest != nil {
		nextVer = latest.VersionNo + 1
	}
	prefix := fmt.Sprintf("static/app_%d/v%d", appID, nextVer)
	store := artifact.DefaultStore()

	writtenKeys := make([]string, 0, len(in.Upsert)+len(in.UpsertUploads))
	consumedUploadRelPaths := make([]string, 0, len(in.UpsertUploads))
	artSvc := artifact.New()

	for rawPath, val := range in.Upsert {
		cleanPath, err := appstorage.NormalizeFilePath(rawPath)
		if err != nil {
			return nil, gerror.Wrapf(err, "静态文件路径 %q 不合法", rawPath)
		}
		data, decErr := artifact.DecodeInlineFileContent(cleanPath, val)
		if decErr != nil {
			return nil, decErr
		}
		storageKey := prefix + "/" + cleanPath
		if err := store.Put(ctx, storageKey, data); err != nil {
			return nil, gerror.Wrapf(err, "写入静态文件 %q 失败", cleanPath)
		}
		writtenKeys = append(writtenKeys, storageKey)
		manifest[cleanPath] = ManifestEntry{
			Path:        cleanPath,
			StorageKey:  storageKey,
			ContentType: appstorage.DetectContentType(cleanPath, data),
			SizeBytes:   int64(len(data)),
		}
	}

	for rawPath, uploadID := range in.UpsertUploads {
		cleanPath, err := appstorage.NormalizeFilePath(rawPath)
		if err != nil {
			return nil, gerror.Wrapf(err, "静态文件路径 %q 不合法", rawPath)
		}
		data, relPath, loadErr := artSvc.LoadUploadedArchive(ctx, appID, artifact.UploadTargetFile, uploadID)
		if loadErr != nil {
			return nil, loadErr
		}
		storageKey := prefix + "/" + cleanPath
		if err := store.Put(ctx, storageKey, data); err != nil {
			return nil, gerror.Wrapf(err, "写入分片上传静态文件 %q 失败", cleanPath)
		}
		writtenKeys = append(writtenKeys, storageKey)
		consumedUploadRelPaths = append(consumedUploadRelPaths, relPath)
		manifest[cleanPath] = ManifestEntry{
			Path:        cleanPath,
			StorageKey:  storageKey,
			ContentType: appstorage.DetectContentType(cleanPath, data),
			SizeBytes:   int64(len(data)),
		}
	}

	if len(manifest) == 0 {
		// 若所有文件均被删除，等价于清空当前静态站点
		for _, k := range writtenKeys {
			_ = store.Delete(ctx, k)
		}
		if err := s.ClearStaticSite(ctx, appID); err != nil {
			return nil, err
		}
		return nil, nil
	}

	if len(manifest) > MaxStaticFileCount {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "静态站点文件数超过上限（最多 %d 个）", MaxStaticFileCount)
	}
	var totalBytes int64
	for _, e := range manifest {
		totalBytes += e.SizeBytes
	}
	if totalBytes > MaxStaticTotalBytes {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "静态站点总体积超过上限（最大 %d MB）", MaxStaticTotalBytes/(1024*1024))
	}
	if meta, _ := billing.DefaultMeter().ResolveAppOwnerMeta(ctx, appID); meta != nil {
		if reason := billing.DefaultMeter().CheckCapacityIncoming(ctx, meta.OwnerUserID, appID, billing.CheckKindStaticWrite, totalBytes); reason != nil {
			for _, k := range writtenKeys {
				_ = store.Delete(ctx, k)
			}
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, reason.Message)
		}
	}

	manifestBytes, _ := json.Marshal(manifest)
	note := strings.TrimSpace(in.Note)
	if note == "" {
		note = "在线文件管理更新"
	}

	var newID int64
	err := dao.AppStaticSites.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if _, err := dao.AppStaticSites.Ctx(ctx).TX(tx).
			Where(do.AppStaticSites{AppId: appID, IsActive: true}).
			Data(do.AppStaticSites{IsActive: false}).
			Update(); err != nil {
			return err
		}
		id, err := dao.AppStaticSites.Ctx(ctx).TX(tx).Data(do.AppStaticSites{
			AppId:         appID,
			VersionNo:     nextVer,
			StoragePrefix: prefix,
			FileCount:     len(manifest),
			TotalBytes:    totalBytes,
			SpaFallback:   spaFallback,
			ManifestJson:  string(manifestBytes),
			IsActive:      true,
			Note:          note,
			CreatedBy:     userID,
		}).InsertAndGetId()
		if err != nil {
			return err
		}
		newID = id
		var appRec *entity.Apps
		if err = dao.Apps.Ctx(ctx).TX(tx).Where(do.Apps{Id: appID}).Scan(&appRec); err == nil && appRec != nil && appRec.ActiveReleaseId <= 0 {
			_, _ = dao.Apps.Ctx(ctx).TX(tx).Where(do.Apps{Id: appID}).Data(do.Apps{Status: consts.AppStatusRunning}).Update()
		}
		return nil
	})
	if err != nil {
		return nil, gerror.Wrap(err, "提交静态文件变更失败")
	}

	InvalidateAppCache(appID)
	for _, relPath := range consumedUploadRelPaths {
		artSvc.DeleteUploadedArchive(ctx, relPath)
	}
	s.pruneOldStaticVersions(ctx, appID)
	return s.GetVersionByID(ctx, newID, true)
}
