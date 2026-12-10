package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Claims 是签名会话令牌的负载。
type Claims struct {
	UserID   uuid.UUID `json:"uid"`
	Username string    `json:"usr"`
	Role     string    `json:"role"`
	Exp      int64     `json:"exp"`
}

// TokenManager 使用 HMAC-SHA256 签发与校验无状态会话令牌，支持水平扩展多副本 API。
type TokenManager struct {
	secret []byte
	ttl    time.Duration
}

func NewTokenManager(masterKey string, ttl time.Duration) *TokenManager {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	// 与数据库加密密钥做域分离派生
	mac := hmac.New(sha256.New, []byte(masterKey))
	_, _ = mac.Write([]byte("bmc-monitor-session-signing-v1"))
	return &TokenManager{
		secret: mac.Sum(nil),
		ttl:    ttl,
	}
}

// Issue 签发用户会话令牌。
func (m *TokenManager) Issue(userID uuid.UUID, username, role string) (string, time.Time, error) {
	exp := time.Now().Add(m.ttl)
	claims := Claims{
		UserID:   userID,
		Username: username,
		Role:     role,
		Exp:      exp.Unix(),
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := m.sign(payload)
	return payload + "." + sig, exp, nil
}

// Verify 校验令牌签名与有效期。
func (m *TokenManager) Verify(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("会话令牌格式非法")
	}
	expected := m.sign(parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
		return nil, errors.New("会话签名无效")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("会话负载解码失败")
	}
	var c Claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, errors.New("会话负载格式非法")
	}
	if time.Now().Unix() > c.Exp {
		return nil, errors.New("会话已过期，请重新登录")
	}
	return &c, nil
}

func (m *TokenManager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// GenerateShareToken 生成高熵随机只读分享令牌及其 SHA-256 哈希（数据库仅存哈希）。
func GenerateShareToken() (rawToken string, hashHex string, err error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	rawToken = "bmcs_" + base64.RawURLEncoding.EncodeToString(buf)
	return rawToken, HashToken(rawToken), nil
}

// HashToken 计算分享令牌的 SHA-256 十六进制摘要。
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}
