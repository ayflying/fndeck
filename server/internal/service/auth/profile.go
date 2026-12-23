package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	v1 "github.com/ayflying/fndeck/server/api/auth/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/jwtutil"
)

const (
	avatarURLPrefix    = "/api/v1/auth/avatars/"
	avatarStorageDir   = "avatars/"
	maxAvatarBytes     = 1024 * 1024 // 单张用户头像上限 1MB
)

var (
	avatarFilenamePattern = regexp.MustCompile(`^u_[0-9]+_[0-9]+\.(png|jpg|webp|gif)$`)
	usernamePattern       = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,32}$`)
)

// UpdateProfile 允许当前通过 Web JWT 登录的用户修改本人用户名、显示昵称、邮箱、头像地址与登录密码。
// 为防止 PAT 被滥用篡改账号归属，PAT 凭据调用会被拒绝。
func (s *Service) UpdateProfile(ctx context.Context, req *v1.UpdateProfileReq) (*v1.UpdateProfileRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if authUser.AuthType == consts.AuthTypePAT {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "个人访问令牌（PAT）不支持修改账号资料，请在控制台登录修改")
	}

	var cur *entity.Users
	if err := dao.Users.Ctx(ctx).Where(do.Users{Id: authUser.UserId}).Scan(&cur); err != nil {
		return nil, gerror.Wrap(err, "查询当前用户失败")
	}
	if cur == nil || cur.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前用户不存在或已被禁用")
	}

	updateData := do.Users{}
	changedFields := make([]string, 0, 5)
	usernameChanged := false
	oldUsername := cur.Username
	var (
		personalWsToRename *entity.Workspaces
		nextPersonalWsSlug string
		prevPersonalWsSlug string
	)

	if req.Username != nil {
		nextUser := strings.TrimSpace(*req.Username)
		if !usernamePattern.MatchString(nextUser) {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "用户名需为 3~32 位字母、数字、下划线或连字符")
		}
		if nextUser != cur.Username {
			cnt, cntErr := dao.Users.Ctx(ctx).
				Where(do.Users{Username: nextUser}).
				WhereNot(dao.Users.Columns().Id, cur.Id).
				Count()
			if cntErr != nil {
				return nil, gerror.Wrap(cntErr, "校验用户名唯一性失败")
			}
			if cnt > 0 {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该用户名已被其他用户占用")
			}

			// 同步查找该用户的个人默认工作空间，使应用默认访问域名自动跟随用户名切换
			wsRec, targetSlug, wsErr := planPersonalWorkspaceRename(ctx, cur.Id, oldUsername, nextUser)
			if wsErr != nil {
				return nil, wsErr
			}
			personalWsToRename = wsRec
			nextPersonalWsSlug = targetSlug
			if wsRec != nil {
				prevPersonalWsSlug = wsRec.Slug
			}

			updateData.Username = nextUser
			cur.Username = nextUser
			usernameChanged = true
			changedFields = append(changedFields, "username")
		}
	}

	if req.Email != nil {
		nextEmail := strings.ToLower(strings.TrimSpace(*req.Email))
		if nextEmail == "" || !strings.Contains(nextEmail, "@") || len(nextEmail) > 128 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "请输入合法的邮箱地址")
		}
		if nextEmail != cur.Email {
			cnt, cntErr := dao.Users.Ctx(ctx).
				Where(do.Users{Email: nextEmail}).
				WhereNot(dao.Users.Columns().Id, cur.Id).
				Count()
			if cntErr != nil {
				return nil, gerror.Wrap(cntErr, "校验邮箱唯一性失败")
			}
			if cnt > 0 {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该邮箱已被其他用户占用")
			}
			updateData.Email = nextEmail
			cur.Email = nextEmail
			changedFields = append(changedFields, "email")
		}
	}

	if req.DisplayName != nil {
		nextDisplay := strings.TrimSpace(*req.DisplayName)
		if nextDisplay == "" {
			nextDisplay = cur.Username
		}
		if nextDisplay != cur.DisplayName {
			updateData.DisplayName = nextDisplay
			cur.DisplayName = nextDisplay
			changedFields = append(changedFields, "display_name")
		}
	}

	var oldInternalAvatar string
	if req.AvatarUrl != nil {
		nextAvatar := strings.TrimSpace(*req.AvatarUrl)
		if err := validateAvatarURL(nextAvatar); err != nil {
			return nil, err
		}
		if nextAvatar != cur.AvatarUrl {
			if strings.HasPrefix(cur.AvatarUrl, avatarURLPrefix) {
				oldInternalAvatar = strings.TrimPrefix(cur.AvatarUrl, avatarURLPrefix)
			}
			updateData.AvatarUrl = nextAvatar
			cur.AvatarUrl = nextAvatar
			changedFields = append(changedFields, "avatar_url")
		}
	}

	if req.NewPassword != nil && strings.TrimSpace(*req.NewPassword) != "" {
		newPwd := *req.NewPassword
		if len(newPwd) < 8 || len(newPwd) > 72 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "新密码长度需在 8~72 位之间")
		}
		curPwd := ""
		if req.CurrentPassword != nil {
			curPwd = *req.CurrentPassword
		}
		if curPwd == "" || !crypto.VerifyPassword(curPwd, cur.PasswordHash) {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "当前密码不正确")
		}
		pwdHash, hashErr := crypto.HashPassword(newPwd)
		if hashErr != nil {
			return nil, hashErr
		}
		updateData.PasswordHash = pwdHash
		changedFields = append(changedFields, "password")
	}

	if len(changedFields) > 0 {
		err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
			if _, txErr := dao.Users.Ctx(ctx).Where(do.Users{Id: cur.Id}).Data(updateData).Update(); txErr != nil {
				return gerror.Wrap(txErr, "更新个人资料失败")
			}
			if personalWsToRename != nil && nextPersonalWsSlug != "" && nextPersonalWsSlug != personalWsToRename.Slug {
				wsUpdate := do.Workspaces{Slug: nextPersonalWsSlug}
				// 仅当默认空间名称仍为系统自动生成的「旧名 的工作空间/空间」时同步更新显示名，不覆盖用户手动重命名
				if personalWsToRename.Name == oldUsername+" 的工作空间" || personalWsToRename.Name == oldUsername+" 的空间" {
					wsUpdate.Name = cur.Username + " 的工作空间"
				}
				if _, txErr := dao.Workspaces.Ctx(ctx).
					Where(do.Workspaces{Id: personalWsToRename.Id}).
					Data(wsUpdate).
					Update(); txErr != nil {
					return gerror.Wrap(txErr, "同步更新个人默认工作空间访问标识失败")
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if personalWsToRename != nil && nextPersonalWsSlug != "" && nextPersonalWsSlug != prevPersonalWsSlug {
			clusterbus.Publish(ctx, clusterbus.TopicDomainInvalidate, "")
		}
		if oldInternalAvatar != "" && avatarFilenamePattern.MatchString(oldInternalAvatar) {
			_ = artifact.DefaultStore().Delete(ctx, avatarStorageDir+oldInternalAvatar)
		}
		auditDetail := map[string]any{
			"changed_fields": changedFields,
			"username":       cur.Username,
		}
		if personalWsToRename != nil && nextPersonalWsSlug != "" && nextPersonalWsSlug != prevPersonalWsSlug {
			auditDetail["workspace_slug_from"] = prevPersonalWsSlug
			auditDetail["workspace_slug_to"] = nextPersonalWsSlug
		}
		audit.Record(ctx, "auth.profile.update", "user", fmt.Sprintf("%d", cur.Id), auditDetail)
	}

	res := &v1.UpdateProfileRes{
		User: v1.UserProfile{
			Id:          cur.Id,
			Username:    cur.Username,
			Email:       cur.Email,
			DisplayName: cur.DisplayName,
			AvatarUrl:   cur.AvatarUrl,
			SystemRole:  cur.SystemRole,
		},
	}
	// 用户名发生变化时同步签发新 JWT，并返回同步更新后的个人默认空间标识
	if usernameChanged {
		if tokenStr, expiresIn, signErr := jwtutil.SignToken(cur.Id, cur.Username, cur.SystemRole); signErr == nil {
			res.AccessToken = tokenStr
			res.ExpiresIn = expiresIn
		}
		if personalWsToRename != nil && nextPersonalWsSlug != "" {
			res.DefaultWorkspace = nextPersonalWsSlug
			res.PreviousWorkspace = prevPersonalWsSlug
		}
	}
	return res, nil
}

// planPersonalWorkspaceRename 定位用户个人默认工作空间，并在改名前校验目标 slug 唯一性与单级横杠泛域名无冲突。
func planPersonalWorkspaceRename(ctx context.Context, userID int64, oldUsername, newUsername string) (*entity.Workspaces, string, error) {
	var owned []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).
		Where(do.Workspaces{OwnerUserId: userID}).
		OrderAsc(dao.Workspaces.Columns().Id).
		Scan(&owned); err != nil {
		return nil, "", gerror.Wrap(err, "查询个人工作空间失败")
	}
	if len(owned) == 0 {
		return nil, "", nil
	}

	oldDefault := buildDefaultWorkspaceSlug(oldUsername)
	oldLower := strings.ToLower(strings.TrimSpace(oldUsername))
	var personal *entity.Workspaces
	for _, w := range owned {
		if w.Slug == oldDefault || w.Slug == oldLower {
			personal = w
			break
		}
	}
	// 兜底：若个人默认空间曾由系统生成随机后缀或命名略有差异，取该用户名下最早创建的默认空间
	if personal == nil {
		personal = owned[0]
	}

	targetSlug := buildDefaultWorkspaceSlug(newUsername)
	if targetSlug == personal.Slug {
		return personal, targetSlug, nil
	}

	// 1. 校验新工作空间 slug 不被其他工作空间占用
	wsConflict, err := dao.Workspaces.Ctx(ctx).
		Where(do.Workspaces{Slug: targetSlug}).
		WhereNot(dao.Workspaces.Columns().Id, personal.Id).
		Count()
	if err != nil {
		return nil, "", gerror.Wrap(err, "校验工作空间访问标识唯一性失败")
	}
	if wsConflict > 0 {
		return nil, "", gerror.NewCodef(gcode.CodeBusinessValidationFailed, "用户名 %q 对应的默认访问域标识 %q 已被其他空间占用，请更换用户名", newUsername, targetSlug)
	}

	// 2. 校验该空间下所有已有应用改用新空间标识后，不与其他空间发生 <app>-<ws> 单级子域名碰撞
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: personal.Id}).Scan(&apps); err != nil {
		return nil, "", gerror.Wrap(err, "查询个人空间应用列表失败")
	}
	for _, a := range apps {
		conflict, cErr := hasSubdomainCollisionWithOtherWorkspaces(ctx, personal.Id, targetSlug, a.Slug)
		if cErr != nil {
			return nil, "", gerror.Wrap(cErr, "校验新访问域名冲突失败")
		}
		if conflict {
			return nil, "", gerror.NewCodef(gcode.CodeBusinessValidationFailed, "切换为 %q 后，应用 %q 的默认域名 %s-%s 将与其他空间已有应用冲突，请更换用户名", newUsername, a.Slug, a.Slug, targetSlug)
		}
	}

	return personal, targetSlug, nil
}

// hasSubdomainCollisionWithOtherWorkspaces 校验 <appSlug>-<wsSlug> 是否与其他工作空间已有应用的单级横杠子域名碰撞。
func hasSubdomainCollisionWithOtherWorkspaces(ctx context.Context, currentWsID int64, wsSlug, appSlug string) (bool, error) {
	combined := appSlug + "-" + wsSlug
	type pair struct {
		appPart string
		wsPart  string
	}
	var others []pair
	wsSlugSet := make(map[string]struct{})
	for i := len(combined) - 1; i > 0; i-- {
		if combined[i] != '-' {
			continue
		}
		aPart := combined[:i]
		wPart := combined[i+1:]
		if wPart == wsSlug || aPart == "" || wPart == "" {
			continue
		}
		others = append(others, pair{appPart: aPart, wsPart: wPart})
		wsSlugSet[wPart] = struct{}{}
	}
	if len(others) == 0 {
		return false, nil
	}
	wsSlugs := make([]string, 0, len(wsSlugSet))
	for s := range wsSlugSet {
		wsSlugs = append(wsSlugs, s)
	}
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Slug, wsSlugs).Scan(&wsList); err != nil {
		return false, err
	}
	wsBySlug := make(map[string]int64, len(wsList))
	for _, w := range wsList {
		if w.Id != currentWsID {
			wsBySlug[w.Slug] = w.Id
		}
	}
	for _, p := range others {
		otherWsID, ok := wsBySlug[p.wsPart]
		if !ok {
			continue
		}
		cnt, err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: otherWsID, Slug: p.appPart}).Count()
		if err != nil {
			return false, err
		}
		if cnt > 0 {
			return true, nil
		}
	}
	return false, nil
}

// UploadAvatar 接收前端裁剪后的图片 Base64，校验真实图片魔数并写入统一存储后端（本地卷或 S3），同步更新用户 avatar_url。
func (s *Service) UploadAvatar(ctx context.Context, req *v1.UploadAvatarReq) (*v1.UploadAvatarRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if authUser.AuthType == consts.AuthTypePAT {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "个人访问令牌（PAT）不支持上传用户头像")
	}

	var cur *entity.Users
	if err := dao.Users.Ctx(ctx).Where(do.Users{Id: authUser.UserId}).Scan(&cur); err != nil {
		return nil, gerror.Wrap(err, "查询当前用户失败")
	}
	if cur == nil || cur.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前用户不存在或已被禁用")
	}

	rawBytes, ext, err := decodeAvatarImage(req.ImageBase64)
	if err != nil {
		return nil, err
	}

	filename := fmt.Sprintf("u_%d_%d.%s", cur.Id, time.Now().UnixNano(), ext)
	storageKey := avatarStorageDir + filename
	if err := artifact.DefaultStore().Put(ctx, storageKey, rawBytes); err != nil {
		return nil, gerror.Wrap(err, "保存用户头像文件失败")
	}

	oldInternalAvatar := ""
	if strings.HasPrefix(cur.AvatarUrl, avatarURLPrefix) {
		oldInternalAvatar = strings.TrimPrefix(cur.AvatarUrl, avatarURLPrefix)
	}
	nextURL := avatarURLPrefix + filename
	if _, err := dao.Users.Ctx(ctx).Where(do.Users{Id: cur.Id}).Data(do.Users{AvatarUrl: nextURL}).Update(); err != nil {
		_ = artifact.DefaultStore().Delete(ctx, storageKey)
		return nil, gerror.Wrap(err, "更新用户头像地址失败")
	}
	if oldInternalAvatar != "" && avatarFilenamePattern.MatchString(oldInternalAvatar) {
		_ = artifact.DefaultStore().Delete(ctx, avatarStorageDir+oldInternalAvatar)
	}
	cur.AvatarUrl = nextURL

	audit.Record(ctx, "auth.avatar.upload", "user", fmt.Sprintf("%d", cur.Id), map[string]any{
		"avatar_url": nextURL,
		"size_bytes": len(rawBytes),
	})

	return &v1.UploadAvatarRes{
		AvatarUrl: nextURL,
		User: v1.UserProfile{
			Id:          cur.Id,
			Username:    cur.Username,
			Email:       cur.Email,
			DisplayName: cur.DisplayName,
			AvatarUrl:   cur.AvatarUrl,
			SystemRole:  cur.SystemRole,
		},
	}, nil
}

// ReadAvatar 按安全文件名白名单读取已上传的用户头像二进制与对应 Content-Type。
func ReadAvatar(ctx context.Context, filename string) ([]byte, string, error) {
	clean := strings.TrimSpace(filename)
	if !avatarFilenamePattern.MatchString(clean) {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "无效的头像文件名")
	}
	raw, err := artifact.DefaultStore().Get(ctx, avatarStorageDir+clean)
	if err != nil {
		return nil, "", err
	}
	ct := http.DetectContentType(raw)
	switch {
	case strings.HasSuffix(clean, ".webp"):
		ct = "image/webp"
	case strings.HasSuffix(clean, ".png"):
		ct = "image/png"
	case strings.HasSuffix(clean, ".jpg"):
		ct = "image/jpeg"
	case strings.HasSuffix(clean, ".gif"):
		ct = "image/gif"
	}
	return raw, ct, nil
}

// validateAvatarURL 校验头像地址安全性，仅允许空串、http(s) URL 或站内头像路径，阻断 javascript:/data: 等风险注入。
func validateAvatarURL(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > 512 {
		return gerror.NewCode(gcode.CodeValidationFailed, "头像地址长度不能超过 512 个字符")
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return nil
	}
	if strings.HasPrefix(raw, avatarURLPrefix) {
		fname := strings.TrimPrefix(raw, avatarURLPrefix)
		if avatarFilenamePattern.MatchString(fname) {
			return nil
		}
	}
	return gerror.NewCode(gcode.CodeValidationFailed, "头像地址仅支持 http(s):// 图片链接或站内上传头像")
}

// decodeAvatarImage 解码 Base64 头像数据并按二进制魔数白名单校验图片格式与大小上限。
func decodeAvatarImage(raw string) ([]byte, string, error) {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, ","); idx >= 0 && strings.HasPrefix(strings.ToLower(s[:idx]), "data:") {
		s = s[idx+1:]
	}
	if s == "" {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "头像图片数据不能为空")
	}
	// 先按 base64 长度做前置保护，防止超大请求耗尽内存
	if len(s) > maxAvatarBytes*2 {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "头像图片不能超过 1MB，请裁剪压缩后重试")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, "", gerror.WrapCode(gcode.CodeValidationFailed, err, "头像图片 Base64 格式无效")
	}
	if len(data) == 0 {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "头像图片内容为空")
	}
	if len(data) > maxAvatarBytes {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "头像图片不能超过 1MB，请裁剪压缩后重试")
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/png":
		return data, "png", nil
	case "image/jpeg":
		return data, "jpg", nil
	case "image/webp":
		return data, "webp", nil
	case "image/gif":
		return data, "gif", nil
	default:
		return nil, "", gerror.NewCodef(gcode.CodeValidationFailed, "不支持的头像图片格式（%s），仅支持 PNG / JPEG / WebP / GIF", contentType)
	}
}
