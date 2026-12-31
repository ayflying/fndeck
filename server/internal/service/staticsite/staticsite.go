// Package staticsite 实现前端静态网页托管（单活目录发布、zip 解压、在线文件管理、同域与云函数混合路由与 SPA 回退）。
package staticsite

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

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
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	// MaxStaticFileCount 单个静态站点允许的最大文件数（防压缩炸弹）。
	MaxStaticFileCount = 2000
	// MaxStaticTotalBytes 单个静态站点解压后允许的最大总字节数（100MB）。
	MaxStaticTotalBytes = 100 * 1024 * 1024
	// maxRetainedStaticVersions 静态托管不保留历史版本，仅保留当前生效的 1 份目录，更新后立即回收旧对象以节省空间。
	maxRetainedStaticVersions = 1
)

// ManifestEntry 描述静态站点清单中单个文件的元信息。
type ManifestEntry struct {
	Path        string `json:"path"`
	StorageKey  string `json:"storage_key"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
}

// SiteVersionView 返回给控制台与 API 的静态站点版本视图。
type SiteVersionView struct {
	Id            int64           `json:"id"`
	AppId         int64           `json:"app_id"`
	VersionNo     int             `json:"version_no"`
	FileCount     int             `json:"file_count"`
	TotalBytes    int64           `json:"total_bytes"`
	SpaFallback   bool            `json:"spa_fallback"`
	IsActive      bool            `json:"is_active"`
	Note          string          `json:"note"`
	CreatedAt     string          `json:"created_at"`
	Files         []ManifestEntry `json:"files,omitempty"`
}

// ActiveSiteSnapshot 为网关缓存的活跃静态版本索引（3 秒 TTL，避免高频静态请求打库）。
type ActiveSiteSnapshot struct {
	VersionID   int64
	VersionNo   int
	SpaFallback bool
	Files       map[string]ManifestEntry // normalized path -> entry
	ExpiresAt   time.Time
}

var (
	cacheMu    sync.RWMutex
	activeSite = make(map[int64]*ActiveSiteSnapshot)
)

// Service 提供静态站点发版、回滚、清空与网关解析能力。
type Service struct{}

// New 创建前端静态网页托管服务实例。
func New() *Service {
	return &Service{}
}

// InvalidateAppCacheLocal 仅失效本进程内的活跃静态站点索引缓存（供集群广播回调使用）。
func InvalidateAppCacheLocal(appID int64) {
	cacheMu.Lock()
	delete(activeSite, appID)
	cacheMu.Unlock()
}

// InvalidateAppCache 发布、回滚或清空静态站点后立即失效本机并广播至全部 Hub 副本。
func InvalidateAppCache(appID int64) {
	InvalidateAppCacheLocal(appID)
	clusterbus.Publish(context.Background(), clusterbus.TopicStaticInvalidateApp, strconv.FormatInt(appID, 10))
}

// DeployFiles 通过“相对路径 → 文本或 base64: 前缀二进制”映射发布新静态版本（极度适合 AI / MCP 一键上线前端）。
func (s *Service) DeployFiles(ctx context.Context, appID, userID int64, files map[string]string, spaFallback bool, note string) (*SiteVersionView, error) {
	if len(files) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "静态站点文件映射不能为空")
	}
	rawMap := make(map[string][]byte, len(files))
	for rawPath, val := range files {
		cleanPath, err := appstorage.NormalizeFilePath(rawPath)
		if err != nil {
			return nil, gerror.Wrapf(err, "静态文件路径 %q 不合法", rawPath)
		}
		data, decErr := artifact.DecodeInlineFileContent(cleanPath, val)
		if decErr != nil {
			return nil, decErr
		}
		rawMap[cleanPath] = data
	}
	return s.commitStaticVersion(ctx, appID, userID, rawMap, spaFallback, note)
}

// DeployBytes 直接将字节内容映射发布为新静态版本（供归档解压、分片 file_uploads 与内联 files 合并发布复用）。
func (s *Service) DeployBytes(ctx context.Context, appID, userID int64, files map[string][]byte, spaFallback bool, note string) (*SiteVersionView, error) {
	if len(files) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "静态站点文件映射不能为空")
	}
	rawMap := make(map[string][]byte, len(files))
	for rawPath, data := range files {
		cleanPath, err := appstorage.NormalizeFilePath(rawPath)
		if err != nil {
			return nil, gerror.Wrapf(err, "静态文件路径 %q 不合法", rawPath)
		}
		rawMap[cleanPath] = data
	}
	return s.commitStaticVersion(ctx, appID, userID, rawMap, spaFallback, note)
}

// DeployZip 解压前端构建产物 zip 压缩包并发布为新静态版本（自动剥离单层顶层目录如 dist/）。
func (s *Service) DeployZip(ctx context.Context, appID, userID int64, zipBytes []byte, spaFallback bool, note string) (*SiteVersionView, error) {
	if len(zipBytes) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "zip 压缩包不能为空")
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无法解析 zip 压缩包："+err.Error())
	}
	if len(zr.File) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "zip 压缩包内无任何文件")
	}

	// 检测是否存在统一单一顶层目录（如 dist/index.html），若有则自动剥离方便用户直接打包 dist 文件夹
	rawPaths := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		rawPaths = append(rawPaths, strings.TrimLeft(strings.ReplaceAll(f.Name, "\\", "/"), "/"))
	}
	stripPrefix := detectCommonTopDir(rawPaths)

	rawMap := make(map[string][]byte, len(rawPaths))
	var totalBytes int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if len(rawMap) >= MaxStaticFileCount {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "静态站点文件数超过上限（最多 %d 个）", MaxStaticFileCount)
		}
		rel := strings.TrimLeft(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if stripPrefix != "" {
			rel = strings.TrimPrefix(rel, stripPrefix)
		}
		cleanPath, pErr := appstorage.NormalizeFilePath(rel)
		if pErr != nil {
			return nil, pErr
		}
		rc, oErr := f.Open()
		if oErr != nil {
			return nil, gerror.Wrapf(oErr, "读取压缩包内文件 %q 失败", cleanPath)
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, MaxStaticTotalBytes+1))
		_ = rc.Close()
		if rErr != nil {
			return nil, gerror.Wrapf(rErr, "解压文件 %q 失败", cleanPath)
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxStaticTotalBytes {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "静态站点解压后总体积超过上限（最大 %d MB）", MaxStaticTotalBytes/(1024*1024))
		}
		rawMap[cleanPath] = data
	}
	if len(rawMap) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "压缩包中未包含有效静态文件")
	}
	return s.commitStaticVersion(ctx, appID, userID, rawMap, spaFallback, note)
}

// DeployArchive 解压 .tar.gz 或 .zip 前端构建产物归档并发布为新静态版本（自动剥离单层顶层目录如 dist/），
// 供短效上传通道（upload_id）与直传归档复用，支持大体积前端与任意二进制资源无损上线。
func (s *Service) DeployArchive(ctx context.Context, appID, userID int64, archiveBytes []byte, spaFallback bool, note string) (*SiteVersionView, error) {
	extracted, err := artifact.ExtractArchiveFiles(archiveBytes, true, "")
	if err != nil {
		return nil, err
	}
	rawMap := make(map[string][]byte, len(extracted))
	for rel, data := range extracted {
		cleanPath, pErr := appstorage.NormalizeFilePath(rel)
		if pErr != nil {
			return nil, pErr
		}
		rawMap[cleanPath] = data
	}
	if len(rawMap) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "压缩包中未包含有效静态文件")
	}
	return s.commitStaticVersion(ctx, appID, userID, rawMap, spaFallback, note)
}

func (s *Service) commitStaticVersion(ctx context.Context, appID, userID int64, rawMap map[string][]byte, spaFallback bool, note string) (*SiteVersionView, error) {
	if len(rawMap) > MaxStaticFileCount {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "静态站点文件数超过上限（最多 %d 个）", MaxStaticFileCount)
	}
	var totalBytes int64
	for _, d := range rawMap {
		totalBytes += int64(len(d))
	}
	if totalBytes > MaxStaticTotalBytes {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "静态站点总体积超过上限（最大 %d MB）", MaxStaticTotalBytes/(1024*1024))
	}
	// 校验前端网页托管容量防刷上限（覆盖 REST 文件、ZIP 上传与 MCP deploy_static 全部入口）
	if meta, _ := billing.DefaultMeter().ResolveAppOwnerMeta(ctx, appID); meta != nil {
		if reason := billing.DefaultMeter().CheckCapacityIncoming(ctx, meta.OwnerUserID, appID, billing.CheckKindStaticWrite, totalBytes); reason != nil {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, reason.Message)
		}
	}

	// 计算递增版本号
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
	manifest := make(map[string]ManifestEntry, len(rawMap))
	store := artifact.DefaultStore()

	keys := make([]string, 0, len(rawMap))
	for k := range rawMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, relPath := range keys {
		data := rawMap[relPath]
		storageKey := prefix + "/" + relPath
		if err := store.Put(ctx, storageKey, data); err != nil {
			return nil, gerror.Wrapf(err, "写入静态文件 %q 失败", relPath)
		}
		manifest[relPath] = ManifestEntry{
			Path:        relPath,
			StorageKey:  storageKey,
			ContentType: appstorage.DetectContentType(relPath, data),
			SizeBytes:   int64(len(data)),
		}
	}

	manifestBytes, _ := json.Marshal(manifest)
	var newID int64
	err := dao.AppStaticSites.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		// 取消旧版本生效标记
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
			Note:          strings.TrimSpace(note),
			CreatedBy:     userID,
		}).InsertAndGetId()
		if err != nil {
			return err
		}
		newID = id
		// 若应用尚未发布后端代码/镜像版本，发布静态站点后自动将状态置为 static（零容器纯静态托管）
		var appRec *entity.Apps
		if err = dao.Apps.Ctx(ctx).TX(tx).Where(do.Apps{Id: appID}).Scan(&appRec); err == nil && appRec != nil && appRec.ActiveReleaseId <= 0 {
			_, _ = dao.Apps.Ctx(ctx).TX(tx).Where(do.Apps{Id: appID}).Data(do.Apps{Status: consts.AppStatusStatic}).Update()
		}
		return nil
	})
	if err != nil {
		return nil, gerror.Wrap(err, "保存静态站点版本失败")
	}

	InvalidateAppCache(appID)
	// 静态托管仅保留当前生效单份目录，立即清理历史记录及不再被引用的旧底层对象
	s.pruneOldStaticVersions(ctx, appID)
	return s.GetVersionByID(ctx, newID, true)
}

// selectStaticVersionsToPrune 从按 version_no DESC 排序的静态版本中筛出超出上限的旧版本，
// 优先保护当前生效（IsActive=true）的版本，再按最新版本号补足至 maxKeep 条。
func selectStaticVersionsToPrune(rows []*entity.AppStaticSites, maxKeep int) (toDelete []*entity.AppStaticSites, keptKeys map[string]struct{}) {
	keptKeys = make(map[string]struct{})
	if maxKeep <= 0 || len(rows) <= maxKeep {
		for _, r := range rows {
			for _, f := range parseManifest(r.ManifestJson) {
				if f.StorageKey != "" {
					keptKeys[f.StorageKey] = struct{}{}
				}
			}
		}
		return nil, keptKeys
	}

	keepIDs := make(map[int64]struct{}, maxKeep)
	for _, r := range rows {
		if r.IsActive {
			keepIDs[r.Id] = struct{}{}
			break
		}
	}
	for _, r := range rows {
		if len(keepIDs) >= maxKeep {
			break
		}
		keepIDs[r.Id] = struct{}{}
	}

	for _, r := range rows {
		if _, ok := keepIDs[r.Id]; ok {
			for _, f := range parseManifest(r.ManifestJson) {
				if f.StorageKey != "" {
					keptKeys[f.StorageKey] = struct{}{}
				}
			}
			continue
		}
		toDelete = append(toDelete, r)
	}
	return toDelete, keptKeys
}

func (s *Service) pruneOldStaticVersions(ctx context.Context, appID int64) {
	var rows []*entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).
		Where(do.AppStaticSites{AppId: appID}).
		OrderDesc(dao.AppStaticSites.Columns().VersionNo).
		Scan(&rows); err != nil {
		return
	}
	toDelete, keptKeys := selectStaticVersionsToPrune(rows, maxRetainedStaticVersions)
	if len(toDelete) == 0 {
		return
	}
	store := artifact.DefaultStore()
	delIDs := make([]int64, 0, len(toDelete))
	for _, r := range toDelete {
		delIDs = append(delIDs, r.Id)
		for _, f := range parseManifest(r.ManifestJson) {
			if f.StorageKey == "" {
				continue
			}
			if _, stillUsed := keptKeys[f.StorageKey]; !stillUsed {
				_ = store.Delete(ctx, f.StorageKey)
			}
		}
	}
	_, _ = dao.AppStaticSites.Ctx(ctx).WhereIn(dao.AppStaticSites.Columns().Id, delIDs).Delete()
}

// ListVersions 返回应用当前生效的静态托管目录（静态托管不保留历史版本，最多返回 1 条生效记录并附带完整文件清单）。
func (s *Service) ListVersions(ctx context.Context, appID int64) ([]SiteVersionView, error) {
	var rows []*entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).
		Where(do.AppStaticSites{AppId: appID, IsActive: true}).
		OrderDesc(dao.AppStaticSites.Columns().VersionNo).
		Limit(1).
		Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询当前静态托管站点失败")
	}
	out := make([]SiteVersionView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toVersionView(r, true))
	}
	return out, nil
}

// GetVersionByID 查询单个静态版本详情。
func (s *Service) GetVersionByID(ctx context.Context, id int64, includeFiles bool) (*SiteVersionView, error) {
	var r *entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{Id: id}).Scan(&r); err != nil || r == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "静态版本不存在")
	}
	v := toVersionView(r, includeFiles)
	return &v, nil
}

// ActivateVersion 切换/回滚到指定历史静态版本，或更新当前版本的 SPA 回退开关。
func (s *Service) ActivateVersion(ctx context.Context, appID, versionID int64, spaFallback *bool) (*SiteVersionView, error) {
	var target *entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{Id: versionID, AppId: appID}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标静态版本不存在")
	}
	err := dao.AppStaticSites.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		if _, err := dao.AppStaticSites.Ctx(ctx).TX(tx).
			Where(do.AppStaticSites{AppId: appID, IsActive: true}).
			Data(do.AppStaticSites{IsActive: false}).
			Update(); err != nil {
			return err
		}
		upd := do.AppStaticSites{IsActive: true}
		if spaFallback != nil {
			upd.SpaFallback = *spaFallback
		}
		_, err := dao.AppStaticSites.Ctx(ctx).TX(tx).
			Where(do.AppStaticSites{Id: target.Id}).
			Data(upd).
			Update()
		return err
	})
	if err != nil {
		return nil, gerror.Wrap(err, "切换静态版本失败")
	}
	InvalidateAppCache(appID)
	return s.GetVersionByID(ctx, target.Id, true)
}

// ClearStaticSite 停用并清理应用的静态托管版本。
func (s *Service) ClearStaticSite(ctx context.Context, appID int64) error {
	var rows []*entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{AppId: appID}).Scan(&rows); err == nil {
		store := artifact.DefaultStore()
		for _, r := range rows {
			for _, f := range parseManifest(r.ManifestJson) {
				_ = store.Delete(ctx, f.StorageKey)
			}
		}
	}
	if _, err := dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{AppId: appID}).Delete(); err != nil {
		return gerror.Wrap(err, "清理静态托管版本失败")
	}
	// 若应用也没有活跃的后端版本，清空静态站后恢复为 created 状态
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err == nil && appRec != nil && appRec.ActiveReleaseId <= 0 {
		_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Data(do.Apps{Status: consts.AppStatusCreated}).Update()
	}
	InvalidateAppCache(appID)
	return nil
}

// ResolveForGateway 根据请求路径在网关层匹配生效的静态文件；若未命中则返回 (nil, nil, false)。
// 路由约定：
//   - 当应用已发布后端版本（hasBackend=true）时：/api 与 /api/* 永不拦截，直接透传后端云函数；
//   - 其他路径（以及未发布后端版本的所有路径）优先匹配精确静态文件与目录 index.html；
//   - 若开启 spa_fallback 且路径不含文件扩展名，且未命中已配置的非根自定义端口路由前缀，则回退至根目录 index.html。
func (s *Service) ResolveForGateway(ctx context.Context, appID int64, hasBackend bool, reqPath string, portRoutes ...tunnel.PortRoute) (*ManifestEntry, []byte, bool) {
	snap := s.loadActiveSnapshot(ctx, appID)
	if snap == nil || len(snap.Files) == 0 {
		return nil, nil, false
	}

	cleanReq := path.Clean("/" + strings.TrimSpace(reqPath))
	// 已发布后端版本时，/api 与 /api/* 永远直通云函数后端
	if hasBackend && (cleanReq == "/api" || strings.HasPrefix(cleanReq, "/api/")) {
		return nil, nil, false
	}

	rel := strings.TrimLeft(cleanReq, "/")
	candidates := make([]string, 0, 3)
	if rel == "" {
		candidates = append(candidates, "index.html")
	} else {
		candidates = append(candidates, rel)
		candidates = append(candidates, strings.TrimRight(rel, "/")+"/index.html")
	}
	// SPA 路由回退：对无文件扩展名的页面路由（且开启 spa_fallback）统一回退至根目录 index.html；
	// 若已命中非根自定义端口路由则跳过 SPA 兜底，让后端对应端口接管。
	if snap.SpaFallback && !strings.Contains(path.Base(rel), ".") {
		if !hasBackend || !tunnel.MatchesCustomPortRoutePrefix(portRoutes, cleanReq) {
			candidates = append(candidates, "index.html")
		}
	}

	for _, c := range candidates {
		entry, ok := snap.Files[c]
		if !ok {
			continue
		}
		data, err := artifact.DefaultStore().Get(ctx, entry.StorageKey)
		if err != nil {
			continue
		}
		cp := entry
		return &cp, data, true
	}
	return nil, nil, false
}

func (s *Service) loadActiveSnapshot(ctx context.Context, appID int64) *ActiveSiteSnapshot {
	now := time.Now()
	cacheMu.RLock()
	if hit, ok := activeSite[appID]; ok && now.Before(hit.ExpiresAt) {
		cacheMu.RUnlock()
		return hit
	}
	cacheMu.RUnlock()

	var rec *entity.AppStaticSites
	_ = dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{
		AppId:    appID,
		IsActive: true,
	}).Scan(&rec)

	snap := &ActiveSiteSnapshot{
		ExpiresAt: now.Add(3 * time.Second),
	}
	if rec != nil {
		snap.VersionID = rec.Id
		snap.VersionNo = rec.VersionNo
		snap.SpaFallback = rec.SpaFallback
		snap.Files = parseManifest(rec.ManifestJson)
	}

	cacheMu.Lock()
	activeSite[appID] = snap
	cacheMu.Unlock()
	return snap
}

func detectCommonTopDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	var top string
	for _, p := range paths {
		idx := strings.IndexByte(p, '/')
		if idx <= 0 {
			return ""
		}
		dir := p[:idx+1]
		if top == "" {
			top = dir
		} else if top != dir {
			return ""
		}
	}
	return top
}

// ParseManifest 解析静态站点清单 JSON，供网关层与边缘快照构建复用。
func ParseManifest(raw string) map[string]ManifestEntry {
	return parseManifest(raw)
}

func parseManifest(raw string) map[string]ManifestEntry {
	out := make(map[string]ManifestEntry)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func toVersionView(r *entity.AppStaticSites, includeFiles bool) SiteVersionView {
	v := SiteVersionView{
		Id:          r.Id,
		AppId:       r.AppId,
		VersionNo:   r.VersionNo,
		FileCount:   r.FileCount,
		TotalBytes:  r.TotalBytes,
		SpaFallback: r.SpaFallback,
		IsActive:    r.IsActive,
		Note:        r.Note,
	}
	if r.CreatedAt != nil {
		v.CreatedAt = r.CreatedAt.Format("Y-m-d H:i:s")
	}
	if includeFiles {
		m := parseManifest(r.ManifestJson)
		files := make([]ManifestEntry, 0, len(m))
		for _, e := range m {
			files = append(files, e)
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
		v.Files = files
	}
	return v
}
