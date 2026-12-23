package auth

import (
	"context"
	"strings"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/auth/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/casdoor"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/jwtutil"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

// AuthConfig 返回登录页公开认证策略（站点名称、自助注册开关与 Casdoor 启用状态）。
func (s *Service) AuthConfig(ctx context.Context) (*v1.AuthConfigRes, error) {
	cdCfg := casdoor.CurrentConfig()
	disableLocal := casdoor.EffectiveDisableLocalUserLogin()
	return &v1.AuthConfigRes{
		SiteTitle:             sysconfig.SiteTitle(),
		AllowRegister:         sysconfig.AllowRegister() && !disableLocal,
		CasdoorEnabled:        cdCfg.Enabled,
		DisableLocalUserLogin: disableLocal,
	}, nil
}

// CasdoorAuthorize 签发防 CSRF state 并生成 Casdoor OAuth2 授权跳转地址。
func (s *Service) CasdoorAuthorize(ctx context.Context, req *v1.CasdoorAuthorizeReq) (*v1.CasdoorAuthorizeRes, error) {
	cdCfg := casdoor.CurrentConfig()
	if !cdCfg.Enabled {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前平台未启用 Casdoor 单点登录")
	}
	state, err := casdoor.GenerateState()
	if err != nil {
		return nil, err
	}
	authURL, err := casdoor.BuildAuthorizeURL(cdCfg, req.RedirectURI, state)
	if err != nil {
		return nil, err
	}
	return &v1.CasdoorAuthorizeRes{AuthorizeURL: authURL}, nil
}

// CasdoorCallback 校验 OAuth2 回调并签发平台 JWT（支持自动匹配已有本地账号或按配置自动建号）。
func (s *Service) CasdoorCallback(ctx context.Context, req *v1.CasdoorCallbackReq) (*v1.CasdoorCallbackRes, error) {
	cdCfg := casdoor.CurrentConfig()
	if !cdCfg.Enabled {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前平台未启用 Casdoor 单点登录")
	}
	if err := casdoor.VerifyAndConsumeState(ctx, req.State); err != nil {
		return nil, err
	}

	cdUser, err := casdoor.ExchangeCodeAndGetUser(ctx, cdCfg, req.Code, req.RedirectURI)
	if err != nil {
		return nil, err
	}

	user, err := s.findOrProvisionCasdoorUser(ctx, cdCfg, cdUser)
	if err != nil {
		return nil, err
	}
	if user.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号已被禁用")
	}

	updateData := do.Users{LastLoginAt: gtime.Now()}
	avatarURL := casdoor.SanitizeAvatarURL(cdCfg.Endpoint, cdUser.Avatar)
	if avatarURL != "" && avatarURL != user.AvatarUrl {
		updateData.AvatarUrl = avatarURL
		user.AvatarUrl = avatarURL
	}
	_, _ = dao.Users.Ctx(ctx).
		Where(do.Users{Id: user.Id}).
		Data(updateData).
		Update()

	tokenStr, expiresIn, err := jwtutil.SignToken(user.Id, user.Username, user.SystemRole)
	if err != nil {
		return nil, err
	}

	return &v1.CasdoorCallbackRes{
		User: v1.UserProfile{
			Id:          user.Id,
			Username:    user.Username,
			Email:       user.Email,
			DisplayName: user.DisplayName,
			AvatarUrl:   user.AvatarUrl,
			SystemRole:  user.SystemRole,
		},
		AccessToken: tokenStr,
		ExpiresIn:   expiresIn,
	}, nil
}

// findOrProvisionCasdoorUser 按相同邮箱（大小写无关）自动绑定已有未删除本地账号，保留原角色与工作空间数据。
// 规则：
// 1. Casdoor 返回了邮箱时，严格按邮箱匹配绑定已有账号；若无同邮箱账号，不按用户名跨邮箱误绑（防止如同名 admin 串号）。
// 2. 仅当 Casdoor 未返回邮箱时，退回按用户名匹配已有账号。
// 3. 未命中已有账号时，按配置决定自动建号或拒绝登录。
func (s *Service) findOrProvisionCasdoorUser(ctx context.Context, cfg casdoor.Config, cdUser *casdoor.UserInfo) (*entity.Users, error) {
	var (
		email    = strings.ToLower(strings.TrimSpace(cdUser.Email))
		rawName  = strings.TrimSpace(cdUser.Name)
		existing *entity.Users
	)

	if email != "" {
		if err := dao.Users.Ctx(ctx).
			Where("LOWER("+dao.Users.Columns().Email+") = ?", email).
			Scan(&existing); err != nil {
			return nil, gerror.Wrap(err, "按邮箱查询本地用户失败")
		}
	} else if rawName != "" {
		if err := dao.Users.Ctx(ctx).Where(do.Users{Username: rawName}).Scan(&existing); err != nil {
			return nil, gerror.Wrap(err, "按用户名查询本地用户失败")
		}
	}
	if existing != nil {
		return existing, nil
	}

	if !cfg.AutoCreateUser {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "未找到匹配的平台账号，且当前未开启 Casdoor 自动建号，请联系管理员开通")
	}

	// 自动为首次 Casdoor 登录用户生成随机高熵占位密码，防止空密码风险。
	randomPwd, err := crypto.GenerateRandomToken("cd_", 24)
	if err != nil {
		return nil, err
	}
	passwordHash, err := crypto.HashPassword(randomPwd)
	if err != nil {
		return nil, err
	}

	baseUsername := casdoor.SanitizeUsername(cdUser.Name, email, cdUser.Sub)
	displayName := strings.TrimSpace(cdUser.DisplayName)
	if displayName == "" {
		displayName = baseUsername
	}
	if len(displayName) > 64 {
		displayName = displayName[:64]
	}

	var created *entity.Users
	err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		totalUsers, txErr := dao.Users.Ctx(ctx).Count()
		if txErr != nil {
			return gerror.Wrap(txErr, "统计平台用户数失败")
		}
		systemRole := consts.SystemRoleUser
		if totalUsers == 0 {
			systemRole = consts.SystemRoleSuperAdmin
		}

		finalUsername := baseUsername
		nameExists, txErr := dao.Users.Ctx(ctx).Where(do.Users{Username: finalUsername}).Count()
		if txErr != nil {
			return gerror.Wrap(txErr, "校验用户名唯一性失败")
		}
		if nameExists > 0 {
			suffix, randErr := crypto.GenerateRandomToken("", 3)
			if randErr != nil {
				return randErr
			}
			if len(finalUsername) > 24 {
				finalUsername = finalUsername[:24]
			}
			finalUsername = finalUsername + "_" + suffix
		}

		finalEmail := email
		if finalEmail == "" {
			// users.email 字段非空唯一，Casdoor 未配置邮箱时使用本地隔离占位邮箱。
			finalEmail = strings.ToLower(finalUsername) + "@casdoor.local"
		}
		emailExists, txErr := dao.Users.Ctx(ctx).Where(do.Users{Email: finalEmail}).Count()
		if txErr != nil {
			return gerror.Wrap(txErr, "校验邮箱唯一性失败")
		}
		if emailExists > 0 {
			suffix, randErr := crypto.GenerateRandomToken("", 3)
			if randErr != nil {
				return randErr
			}
			finalEmail = strings.ToLower(finalUsername) + "+" + suffix + "@casdoor.local"
		}

		avatarURL := casdoor.SanitizeAvatarURL(cfg.Endpoint, cdUser.Avatar)
		userId, txErr := dao.Users.Ctx(ctx).Data(do.Users{
			Username:     finalUsername,
			Email:        finalEmail,
			PasswordHash: passwordHash,
			DisplayName:  displayName,
			AvatarUrl:    avatarURL,
			SystemRole:   systemRole,
			Status:       consts.UserStatusActive,
		}).InsertAndGetId()
		if txErr != nil {
			return gerror.Wrap(txErr, "自动创建 Casdoor 本地用户失败")
		}

		if _, txErr = createDefaultWorkspaceTx(ctx, userId, finalUsername, displayName); txErr != nil {
			return txErr
		}
		if txErr = assignDefaultUserGroupTx(ctx, userId, systemRole); txErr != nil {
			return txErr
		}

		created = &entity.Users{
			Id:          userId,
			Username:    finalUsername,
			Email:       finalEmail,
			DisplayName: displayName,
			AvatarUrl:   avatarURL,
			SystemRole:  systemRole,
			Status:      consts.UserStatusActive,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}
