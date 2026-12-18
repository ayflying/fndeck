// Package jwtutil 提供基于 HS256 的 JWT 签发与校验能力。
package jwtutil

import (
	"os"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/golang-jwt/jwt/v5"
)

const (
	// DefaultTTLSeconds 默认 JWT 有效期为 7 天。
	DefaultTTLSeconds int64 = 7 * 24 * 3600
	tokenIssuer             = "fndeck"
)

// Claims 定义 fndeck 用户会话 JWT 载荷。
type Claims struct {
	UserId     int64  `json:"uid"`
	Username   string `json:"username"`
	SystemRole string `json:"system_role"`
	jwt.RegisteredClaims
}

func loadJWTSecret() ([]byte, error) {
	secret := strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET"))
	if secret == "" {
		return nil, gerror.New("未配置环境变量 FNDECK_JWT_SECRET")
	}
	return []byte(secret), nil
}

// SignToken 为指定用户签发 HS256 JWT，并返回令牌与有效期秒数。
func SignToken(userId int64, username, systemRole string) (string, int64, error) {
	secret, err := loadJWTSecret()
	if err != nil {
		return "", 0, err
	}
	now := time.Now()
	claims := Claims{
		UserId:     userId,
		Username:   username,
		SystemRole: systemRole,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Duration(DefaultTTLSeconds) * time.Second)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(secret)
	if err != nil {
		return "", 0, gerror.Wrap(err, "签发 JWT 失败")
	}
	return signed, DefaultTTLSeconds, nil
}

// ParseToken 校验并解析 HS256 JWT。
func ParseToken(tokenStr string) (*Claims, error) {
	secret, err := loadJWTSecret()
	if err != nil {
		return nil, err
	}
	claims := &Claims{}
	parsed, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "不支持的 JWT 签名算法")
		}
		return secret, nil
	})
	if err != nil || !parsed.Valid {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无效或已过期的访问令牌")
	}
	return claims, nil
}
