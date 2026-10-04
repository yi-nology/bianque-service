// Package credentials 凭证平面：类型声明（Registry）、实例存储（Store）、信封加密（MasterKey）、
// 注入物化（Stager）。不 import service/agentkit——与运行时的装配在 main.go 完成。
package credentials

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	ekitretry "git.enjoye.top/enjoydream/ekit/pkg/retry"
)

// DefaultKeyEnv 主密钥环境变量缺省名（conf credentials.master_key_env 可覆盖）。
const DefaultKeyEnv = "BQ_CREDENTIAL_KEY"

// MasterKey AES-256-GCM 主密钥。env 优先；否则读 <dataDir>/credentials.key（0600），缺则生成。
type MasterKey struct{ b []byte }

// LoadMasterKey envVal 非空时按 hex(64 字符)/base64(32B) 解码；否则落文件密钥。
func LoadMasterKey(envVal, dataDir string) (*MasterKey, error) {
	if envVal != "" {
		b, err := decodeKey(envVal)
		if err != nil {
			return nil, fmt.Errorf("主密钥环境变量非法: %w", err)
		}
		return &MasterKey{b: b}, nil
	}
	path := filepath.Join(dataDir, "credentials.key")
	if raw, err := os.ReadFile(path); err == nil {
		b, err := decodeKey(string(raw))
		if err != nil {
			return nil, fmt.Errorf("密钥文件 %s 非法: %w", path, err)
		}
		return &MasterKey{b: b}, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	// O_EXCL 独占创建：双副本共享 data 目录同时首启时，防止 A/B 各生成一把钥匙、
	// 落盘文件与内存密钥错配导致密文互不可解（自挖 bug ④）。败者回读胜者写入的钥匙。
	// 写前补 MkdirAll：fresh clone / PG 存储下 data 目录可能不存在，OpenFile 直接 open 失败（首启必踩）。
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("主密钥目录创建失败: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if os.IsExist(err) {
			// 败者回读：胜者可能尚未写完（O_EXCL 命中≠写入可见），读到空/半截会误判
			// 密钥非法——短退避重试后再判错（注释自述场景即「双副本同时首启」，恰是竞态窗口）。
			// 退避骨架单源 ekit/pkg/retry.Do（ekit v0.34.0；init 路径无 ctx 传 nil）。
			k, rerr := readMasterKeyWithRetry(path)
			if rerr != nil {
				return nil, fmt.Errorf("主密钥回读失败（他进程写入未就绪?）: %w", rerr)
			}
			return k, nil
		}
		return nil, fmt.Errorf("主密钥文件生成失败: %w", err)
	}
	if _, werr := f.Write([]byte(hex.EncodeToString(b))); werr != nil {
		_ = f.Close()
		return nil, werr
	}
	if cerr := f.Close(); cerr != nil {
		return nil, cerr
	}
	return &MasterKey{b: b}, nil
}

// readMasterKeyWithRetry 双副本首启败者回读：5 次 × 200ms 固定退避，任一次读到
// 合法密钥即成功；全败返回最后一次错误。
func readMasterKeyWithRetry(path string) (*MasterKey, error) {
	var k *MasterKey
	err := ekitretry.Do(context.TODO(), ekitretry.Config{Attempts: 5, Delay: 200 * time.Millisecond}, func(_ int) error {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		key, derr := decodeKey(string(raw))
		if derr != nil {
			return derr
		}
		k = &MasterKey{b: key}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return k, nil
}

func decodeKey(v string) ([]byte, error) {
	if b, err := hex.DecodeString(v); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(v); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("须为 32 字节（hex 64 字符或标准 base64）")
}

// Seal 信封 = base64(nonce || ct || tag)，AAD 绑定 typ+name（防换名粘贴密文）。
func (k *MasterKey) Seal(name, typ string, plaintext []byte) (string, error) {
	gcm, err := k.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, plaintext, []byte(typ+"\n"+name))
	return base64.StdEncoding.EncodeToString(out), nil
}

// Open 解封；AAD 不符（换名/换类型/错钥）返回错误。
func (k *MasterKey) Open(name, typ, enc string) ([]byte, error) {
	gcm, err := k.gcm()
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("密文过短")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(typ+"\n"+name))
}

func (k *MasterKey) gcm() (cipher.AEAD, error) {
	blk, err := aes.NewCipher(k.b)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// Fingerprint 掩码指纹（mask: fingerprint 模式）：SHA256 前 12 hex。
func Fingerprint(plaintext []byte) string {
	sum := sha256.Sum256(plaintext)
	return "SHA256:" + hex.EncodeToString(sum[:])[:12]
}
