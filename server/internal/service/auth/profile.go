package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/auth/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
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
		if _, err := dao.Users.Ctx(ctx).Where(do.Users{Id: cur.Id}).Data(updateData).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新个人资料失败")
		}
		if oldInternalAvatar != "" && avatarFilenamePattern.MatchString(oldInternalAvatar) {
			_ = artifact.DefaultStore().Delete(ctx, avatarStorageDir+oldInternalAvatar)
		}
		audit.Record(ctx, "auth.profile.update", "user", fmt.Sprintf("%d", cur.Id), map[string]any{
			"changed_fields": changedFields,
			"username":       cur.Username,
		})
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
	// 用户名发生变化时同步签发新 JWT，保证令牌内 username 声明与数据库一致
	if usernameChanged {
		if tokenStr, expiresIn, signErr := jwtutil.SignToken(cur.Id, cur.Username, cur.SystemRole); signErr == nil {
			res.AccessToken = tokenStr
			res.ExpiresIn = expiresIn
		}
	}
	return res, nil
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
