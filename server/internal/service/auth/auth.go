// Package auth 实现多用户注册、登录以及 JWT / PAT 双通道 Bearer 令牌认证逻辑。
package auth

import (
	"context"
	"encoding/json"
	"strings"
	"time"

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
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/casdoor"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/jwtutil"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

// Service 提供用户认证与令牌解析能力。
type Service struct{}

// New 创建认证服务实例。
func New() *Service {
	return &Service{}
}

// Register 注册新用户并在同一事务中创建个人默认工作空间。
// 首个注册成功的用户自动授予 super_admin 角色，便于开箱初始化平台。
func (s *Service) Register(ctx context.Context, req *v1.RegisterReq) (*v1.RegisterRes, error) {
	var (
		username    = strings.TrimSpace(req.Username)
		email       = strings.ToLower(strings.TrimSpace(req.Email))
		displayName = strings.TrimSpace(req.DisplayName)
	)
	if displayName == "" {
		displayName = username
	}

	// 检查用户名和邮箱唯一性（GoFrame 自动过滤已软删除记录）
	usernameExists, err := dao.Users.Ctx(ctx).Where(do.Users{Username: username}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验用户名唯一性失败")
	}
	if usernameExists > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "用户名已被注册")
	}
	emailExists, err := dao.Users.Ctx(ctx).Where(do.Users{Email: email}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验邮箱唯一性失败")
	}
	if emailExists > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "邮箱已被注册")
	}

	passwordHash, err := crypto.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}

	var (
		userId      int64
		systemRole  = consts.SystemRoleUser
		defaultSlug = buildDefaultWorkspaceSlug(username)
	)

	err = g.DB().Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		// 事务内确认当前是否首个注册用户；首个用户自动成为平台超管
		totalUsers, txErr := dao.Users.Ctx(ctx).Count()
		if txErr != nil {
			return gerror.Wrap(txErr, "统计平台用户数失败")
		}
		if totalUsers == 0 {
			systemRole = consts.SystemRoleSuperAdmin
		} else if casdoor.EffectiveDisableLocalUserLogin() {
			return gerror.NewCode(gcode.CodeNotAuthorized, "当前平台已关闭普通用户本地注册，请使用 Casdoor 登录")
		} else if !sysconfig.AllowRegister() {
			return gerror.NewCode(gcode.CodeNotAuthorized, "当前平台已关闭自助注册，请联系管理员开通账号")
		}

		userId, txErr = dao.Users.Ctx(ctx).Data(do.Users{
			Username:     username,
			Email:        email,
			PasswordHash: passwordHash,
			DisplayName:  displayName,
			SystemRole:   systemRole,
			Status:       consts.UserStatusActive,
		}).InsertAndGetId()
		if txErr != nil {
			return gerror.Wrap(txErr, "创建用户记录失败")
		}

		defaultSlug, txErr = createDefaultWorkspaceTx(ctx, userId, username, displayName)
		if txErr != nil {
			return txErr
		}
		return assignDefaultUserGroupTx(ctx, userId, systemRole)
	})
	if err != nil {
		return nil, err
	}

	tokenStr, expiresIn, err := jwtutil.SignToken(userId, username, systemRole)
	if err != nil {
		return nil, err
	}

	return &v1.RegisterRes{
		User: v1.UserProfile{
			Id:          userId,
			Username:    username,
			Email:       email,
			DisplayName: displayName,
			SystemRole:  systemRole,
		},
		DefaultWorkspace: defaultSlug,
		AccessToken:      tokenStr,
		ExpiresIn:        expiresIn,
	}, nil
}

// Login 校验用户名/邮箱与密码，成功后签发 JWT（内置按账号与来源 IP 防爆破限流）。
func (s *Service) Login(ctx context.Context, req *v1.LoginReq) (*v1.LoginRes, error) {
	account := strings.TrimSpace(req.Account)
	clientIP := extractLoginClientIP(ctx)
	if err := checkLoginRateLimit(ctx, account, clientIP); err != nil {
		return nil, err
	}

	var user *entity.Users
	err := dao.Users.Ctx(ctx).
		Where(do.Users{Username: account}).
		WhereOr(do.Users{Email: strings.ToLower(account)}).
		Scan(&user)
	if err != nil {
		return nil, gerror.Wrap(err, "查询登录用户失败")
	}
	if user == nil || !crypto.VerifyPassword(req.Password, user.PasswordHash) {
		recordLoginFailure(ctx, account, clientIP)
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "用户名或密码错误")
	}
	if user.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号已被禁用")
	}
	// 开启 Casdoor 且勾选“关闭普通用户本地登录”时，仅超级管理员保留本地账密应急登录通道；
	// 在密码校验之后再检查角色，避免通过报错差异被枚举管理员账号。
	if casdoor.EffectiveDisableLocalUserLogin() && user.SystemRole != consts.SystemRoleSuperAdmin {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前平台已关闭普通用户账号密码登录，请使用 Casdoor 登录")
	}
	clearLoginFailure(ctx, account)

	// 更新最近登录时间（仅写入业务字段，updated_at 由框架自动维护）
	_, _ = dao.Users.Ctx(ctx).
		Where(do.Users{Id: user.Id}).
		Data(do.Users{LastLoginAt: gtime.Now()}).
		Update()

	tokenStr, expiresIn, err := jwtutil.SignToken(user.Id, user.Username, user.SystemRole)
	if err != nil {
		return nil, err
	}

	return &v1.LoginRes{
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

// Me 返回当前上下文中的认证用户与凭证边界信息。
func (s *Service) Me(ctx context.Context) (*v1.MeRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	scopes := authUser.PATScopes
	if scopes == nil {
		scopes = []string{}
	}
	return &v1.MeRes{
		User: v1.UserProfile{
			Id:          authUser.UserId,
			Username:    authUser.Username,
			Email:       authUser.Email,
			DisplayName: authUser.DisplayName,
			AvatarUrl:   authUser.AvatarUrl,
			SystemRole:  authUser.SystemRole,
		},
		AuthType:       authUser.AuthType,
		PATWorkspaceId: authUser.PATWorkspaceId,
		PATScopes:      scopes,
	}, nil
}

// AuthenticateBearer 统一解析 Authorization Bearer 令牌，自动区分 PAT（fnd_ 前缀）与 JWT。
func (s *Service) AuthenticateBearer(ctx context.Context, rawToken string) (*bizctx.AuthUser, error) {
	token := strings.TrimSpace(rawToken)
	if token == "" {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "缺少访问令牌")
	}
	if strings.HasPrefix(token, consts.PATPrefix) {
		return s.authenticatePAT(ctx, token)
	}
	return s.authenticateJWT(ctx, token)
}

func (s *Service) authenticateJWT(ctx context.Context, token string) (*bizctx.AuthUser, error) {
	claims, err := jwtutil.ParseToken(token)
	if err != nil {
		return nil, err
	}
	var user *entity.Users
	err = dao.Users.Ctx(ctx).Where(do.Users{Id: claims.UserId}).Scan(&user)
	if err != nil {
		return nil, gerror.Wrap(err, "加载用户信息失败")
	}
	if user == nil || user.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "用户不存在或已被禁用")
	}
	return &bizctx.AuthUser{
		UserId:      user.Id,
		Username:    user.Username,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		AvatarUrl:   user.AvatarUrl,
		SystemRole:  user.SystemRole,
		AuthType:    consts.AuthTypeJWT,
	}, nil
}

func (s *Service) authenticatePAT(ctx context.Context, plainToken string) (*bizctx.AuthUser, error) {
	tokenHash := crypto.SHA256Hex(plainToken)

	var pat *entity.ApiTokens
	err := dao.ApiTokens.Ctx(ctx).Where(do.ApiTokens{TokenHash: tokenHash}).Scan(&pat)
	if err != nil {
		return nil, gerror.Wrap(err, "校验个人访问令牌失败")
	}
	if pat == nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "个人访问令牌无效")
	}
	if pat.RevokedAt != nil && !pat.RevokedAt.IsZero() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "个人访问令牌已被吊销")
	}
	if pat.ExpiresAt != nil && !pat.ExpiresAt.IsZero() && pat.ExpiresAt.Time.Before(time.Now()) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "个人访问令牌已过期")
	}

	var user *entity.Users
	err = dao.Users.Ctx(ctx).Where(do.Users{Id: pat.UserId}).Scan(&user)
	if err != nil {
		return nil, gerror.Wrap(err, "加载令牌所属用户失败")
	}
	if user == nil || user.Status != consts.UserStatusActive {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "令牌所属用户不存在或已被禁用")
	}

	var scopes []string
	if pat.Scopes != "" {
		_ = json.Unmarshal([]byte(pat.Scopes), &scopes)
	}

	// 记录令牌最近使用时间
	_, _ = dao.ApiTokens.Ctx(ctx).
		Where(do.ApiTokens{Id: pat.Id}).
		Data(do.ApiTokens{LastUsedAt: gtime.Now()}).
		Update()

	return &bizctx.AuthUser{
		UserId:         user.Id,
		Username:       user.Username,
		Email:          user.Email,
		DisplayName:    user.DisplayName,
		AvatarUrl:      user.AvatarUrl,
		SystemRole:     user.SystemRole,
		AuthType:       consts.AuthTypePAT,
		PATId:          pat.Id,
		PATWorkspaceId: pat.WorkspaceId,
		PATScopes:      scopes,
	}, nil
}

// createDefaultWorkspaceTx 在当前数据库事务内为新用户创建个人默认工作空间并绑定所有者角色。
func createDefaultWorkspaceTx(ctx context.Context, userId int64, username, displayName string) (string, error) {
	defaultSlug := buildDefaultWorkspaceSlug(username)
	slugCount, err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: defaultSlug}).Count()
	if err != nil {
		return "", gerror.Wrap(err, "校验默认工作空间标识失败")
	}
	if slugCount > 0 {
		suffix, randErr := crypto.GenerateRandomToken("", 3)
		if randErr != nil {
			return "", randErr
		}
		defaultSlug = defaultSlug + "-" + suffix
	}

	wsId, err := dao.Workspaces.Ctx(ctx).Data(do.Workspaces{
		Slug:        defaultSlug,
		Name:        displayName + " 的工作空间",
		OwnerUserId: userId,
		QuotaJson:   `{"max_apps":20,"max_pg_schemas":5,"allow_custom_image":false}`,
	}).InsertAndGetId()
	if err != nil {
		return "", gerror.Wrap(err, "创建默认工作空间失败")
	}

	_, err = dao.WorkspaceMembers.Ctx(ctx).Data(do.WorkspaceMembers{
		WorkspaceId: wsId,
		UserId:      userId,
		Role:        consts.WorkspaceRoleOwner,
	}).Insert()
	if err != nil {
		return "", gerror.Wrap(err, "写入默认工作空间所有者关系失败")
	}
	return defaultSlug, nil
}

// assignDefaultUserGroupTx 按系统管理基础配置中的「新注册默认用户组」，将新注册的普通用户自动加入该用户组。
// 若未设置（<= 0）或目标用户组已被删除，则不自动分配（未分组用户默认禁止创建应用，需管理员手动加入用户组）。
func assignDefaultUserGroupTx(ctx context.Context, userID int64, systemRole string) error {
	if systemRole == consts.SystemRoleSuperAdmin || userID <= 0 {
		return nil
	}
	groupID := sysconfig.DefaultUserGroupID()
	if groupID <= 0 {
		return nil
	}
	var grp *entity.UserGroups
	if err := dao.UserGroups.Ctx(ctx).Where(do.UserGroups{Id: groupID}).Scan(&grp); err != nil {
		return gerror.Wrap(err, "查询默认注册用户组失败")
	}
	if grp == nil {
		return nil
	}
	if _, err := dao.UserGroupMembers.Ctx(ctx).Data(do.UserGroupMembers{
		GroupId: grp.Id,
		UserId:  userID,
	}).Insert(); err != nil {
		return gerror.Wrap(err, "自动加入默认注册用户组失败")
	}
	return nil
}

// buildDefaultWorkspaceSlug 将用户名规范化为符合子域名规则的小写连字符 slug。
func buildDefaultWorkspaceSlug(username string) string {
	lower := strings.ToLower(username)
	var b strings.Builder
	for _, r := range lower {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '_' || r == '-':
			b.WriteRune('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) < 2 {
		slug = "ws-" + slug
	}
	if len(slug) > 24 {
		slug = strings.TrimRight(slug[:24], "-")
	}
	return slug
}
