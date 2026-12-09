package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Cipher 使用 AES-256-GCM 加密 BMC 凭据与通知渠道密钥。
// 密文格式："v<version>:<base64(nonce || ciphertext)>"，便于后续平滑做主密钥轮换。
type Cipher struct {
	version int
	gcm     cipher.AEAD
}

// NewCipher 从任意长度主密钥字符串派生 32 字节 AES-256 密钥。
// 生产环境建议传入 32 字节以上的高熵随机串。
func NewCipher(masterKey string, version int) (*Cipher, error) {
	if strings.TrimSpace(masterKey) == "" {
		return nil, errors.New("MASTER_KEY 不能为空")
	}
	if version <= 0 {
		version = 1
	}
	sum := sha256.Sum256([]byte(masterKey))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("初始化 AES 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 失败: %w", err)
	}
	return &Cipher{version: version, gcm: gcm}, nil
}

// Version 返回当前主密钥版本号。
func (c *Cipher) Version() int {
	return c.version
}

// Encrypt 加密明文字符串。
func (c *Cipher) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("生成随机 nonce 失败: %w", err)
	}
	sealed := c.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return fmt.Sprintf("v%d:%s", c.version, base64.StdEncoding.EncodeToString(sealed)), nil
}

// Decrypt 解密由 Encrypt 产生的密文。
func (c *Cipher) Decrypt(encoded string) (string, error) {
	parts := strings.SplitN(encoded, ":", 2)
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "v") {
		return "", errors.New("密文格式非法")
	}
	raw, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("密文 base64 解码失败: %w", err)
	}
	ns := c.gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("密文长度不足")
	}
	plain, err := c.gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("密文解密校验失败: %w", err)
	}
	return string(plain), nil
}
