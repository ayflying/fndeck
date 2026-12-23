// Package pgschema 为开启进阶数据库能力的应用自动分配独立 PostgreSQL Schema 与低权限专属账号。
// 严格遵循最小权限原则：撤销新账号在 public Schema 的写入权限，仅授予其专属 Schema 的对象操作权限。
package pgschema

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

var safeIdentifierRe = regexp.MustCompile(`^[a-z][a-z0-9_]{2,62}$`)

// ProvisionResult 记录自动分配后的独立 Schema 与加密连接串信息。
type ProvisionResult struct {
	SchemaName string
	RoleName   string
	DSNCipher  string
}

// Service 提供独立 PG Schema 生命周期管理。
type Service struct{}

// New 创建 PG Schema 管理器。
func New() *Service {
	return &Service{}
}

// SchemaNameForApp 返回应用专属独立 Schema 规范名称。
func SchemaNameForApp(workspaceId, appId int64) string {
	return fmt.Sprintf("app_%d_%d", workspaceId, appId)
}

// RoleNameForApp 返回应用专属低权限 PostgreSQL 角色名称。
func RoleNameForApp(workspaceId, appId int64) string {
	return fmt.Sprintf("fnd_app_%d_%d", workspaceId, appId)
}

// IsSafeIdentifier 校验 PostgreSQL 标识符是否满足安全白名单字符集，杜绝 SQL 拼接注入。
func IsSafeIdentifier(ident string) bool {
	return safeIdentifierRe.MatchString(ident)
}

// Provision 为指定工作空间和应用创建独立隔离 Schema 与低权限角色，返回加密后的专属 DATABASE_URL。
func (s *Service) Provision(ctx context.Context, workspaceId, appId int64) (*ProvisionResult, error) {
	adminDSN, err := SelectAdminDSNForApp(appId)
	if err != nil {
		return nil, err
	}
	return s.ProvisionOnDSN(ctx, workspaceId, appId, adminDSN)
}

// ProvisionOnDSN 在指定目标 PG 实例的管理连接串上创建应用专属独立 Schema 与低权限角色。
func (s *Service) ProvisionOnDSN(ctx context.Context, workspaceId, appId int64, adminDSN string) (*ProvisionResult, error) {
	schemaName := SchemaNameForApp(workspaceId, appId)
	roleName := RoleNameForApp(workspaceId, appId)
	if !IsSafeIdentifier(schemaName) || !IsSafeIdentifier(roleName) {
		return nil, gerror.New("生成的数据库标识符不合法")
	}

	rawPass, err := crypto.GenerateRandomToken("pg_", 18)
	if err != nil {
		return nil, err
	}

	sqlDB, err := openAdminPoolForDSN(adminDSN)
	if err != nil {
		return nil, gerror.Wrap(err, "获取目标 PostgreSQL 实例连接失败")
	}

	// 1. 创建专属登录角色（禁止 SUPERUSER / CREATEDB / CREATEROLE / INHERIT，并限制单租户最大连接数防打爆共享实例）
	createRoleSQL := fmt.Sprintf(
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN
				CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT CONNECTION LIMIT 10;
			ELSE
				ALTER ROLE %s WITH PASSWORD '%s' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT CONNECTION LIMIT 10;
			END IF;
		END $$;`,
		roleName, roleName, rawPass, roleName, rawPass,
	)
	if _, err = sqlDB.ExecContext(ctx, createRoleSQL); err != nil {
		return nil, gerror.Wrap(err, "创建应用专属数据库角色失败")
	}

	// 2. 创建独立 Schema 并授权，同时回收 public Schema 对 PUBLIC 与该租户角色的权限，
	// 并为租户角色强制绑定 search_path 与默认语句/锁超时，确保即使通过 DATABASE_URL 直连也无法越界或耗尽资源。
	// 先显式保留 CURRENT_USER 对 public 的访问权，避免管理账号受 REVOKE FROM PUBLIC 影响。
	_, _ = sqlDB.ExecContext(ctx, `GRANT USAGE, CREATE ON SCHEMA public TO CURRENT_USER`)
	_, _ = sqlDB.ExecContext(ctx, `REVOKE ALL ON SCHEMA public FROM PUBLIC`)

	setupSQLs := []string{
		fmt.Sprintf(`GRANT %s TO CURRENT_USER`, roleName),
		fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS %s AUTHORIZATION %s`, schemaName, roleName),
		fmt.Sprintf(`REVOKE ALL ON SCHEMA public FROM %s`, roleName),
		fmt.Sprintf(`GRANT USAGE, CREATE ON SCHEMA %s TO %s`, schemaName, roleName),
		fmt.Sprintf(`ALTER ROLE %s SET search_path TO %s`, roleName, schemaName),
		fmt.Sprintf(`ALTER ROLE %s SET statement_timeout = '30s'`, roleName),
		fmt.Sprintf(`ALTER ROLE %s SET lock_timeout = '10s'`, roleName),
	}
	for _, stmt := range setupSQLs {
		if _, err = sqlDB.ExecContext(ctx, stmt); err != nil {
			return nil, gerror.Wrap(err, "初始化独立 PostgreSQL Schema 权限失败")
		}
	}

	dsn, err := buildTenantDSN(adminDSN, roleName, rawPass, schemaName)
	if err != nil {
		return nil, err
	}
	dsnCipher, err := crypto.EncryptSecret(dsn)
	if err != nil {
		return nil, gerror.Wrap(err, "加密独立数据库连接串失败")
	}

	return &ProvisionResult{
		SchemaName: schemaName,
		RoleName:   roleName,
		DSNCipher:  dsnCipher,
	}, nil
}

// Drop 清理已分配的独立 Schema 与专属角色（当删除应用且 keep_data=false 时调用，支持多 PG 实例池）。
func (s *Service) Drop(ctx context.Context, workspaceId, appId int64, schemaName string, pgDsnCipher ...string) error {
	cipher := ""
	if len(pgDsnCipher) > 0 {
		cipher = pgDsnCipher[0]
	}
	return s.DropWithNodeID(ctx, workspaceId, appId, schemaName, 0, cipher)
}

// DropWithNodeID 按绑定的 PG 数据节点 ID（优先）或加密 DSN 清理目标实例中的独立 Schema 与角色。
func (s *Service) DropWithNodeID(ctx context.Context, workspaceId, appId int64, schemaName string, pgNodeID int64, pgDsnCipher string) error {
	if schemaName == "" {
		return nil
	}
	roleName := RoleNameForApp(workspaceId, appId)
	if !IsSafeIdentifier(schemaName) || !IsSafeIdentifier(roleName) {
		return gerror.New("待回收的 Schema 或角色标识符不合法")
	}
	CloseTenantPool(pgDsnCipher)
	sqlDB, _, err := ResolveExecPoolWithNodeID(ctx, pgNodeID, pgDsnCipher, false)
	if err != nil {
		return err
	}
	// 先尽力终止该专属角色残留的活动连接并清理其拥有对象，防止 DROP SCHEMA/ROLE 因锁或依赖对象失败
	_, _ = sqlDB.ExecContext(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1 AND pid <> pg_backend_pid()`, roleName)
	if _, err = sqlDB.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, schemaName)); err != nil {
		return gerror.Wrap(err, "删除应用独立 Schema 失败")
	}
	_, _ = sqlDB.ExecContext(ctx, fmt.Sprintf(`DROP OWNED BY %s CASCADE`, roleName))
	if _, err = sqlDB.ExecContext(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, roleName)); err != nil {
		return gerror.Wrap(err, "删除应用专属数据库角色失败")
	}
	return nil
}

// buildTenantDSN 基于目标管理 DSN 的主机/库名构造指向独立 Schema 的租户连接串。
func buildTenantDSN(baseDSN, roleName, password, schemaName string) (string, error) {
	baseDSN = strings.TrimSpace(baseDSN)
	if baseDSN == "" {
		return "", gerror.New("未配置目标 PostgreSQL 连接串，无法构造独立 Schema 连接串")
	}
	u, err := url.Parse(baseDSN)
	if err != nil {
		return "", gerror.Wrap(err, "解析基础 FNDECK_DB_DSN 失败")
	}
	u.User = url.UserPassword(roleName, password)
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
