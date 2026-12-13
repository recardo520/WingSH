package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"

	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"wingsh/internal/platform"
)

const masterKeyFile = "master.key"

// LocalKeyStore owns the installation encryption key in the application data directory.
type LocalKeyStore struct{ Dir string }

func LoadOrCreateLocalKey(dir string) ([]byte, error) { return (LocalKeyStore{Dir: dir}).Key() }

func (l LocalKeyStore) Key() ([]byte, error) {
	absDir, err := filepath.Abs(l.Dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDir, 0700); err != nil {
		return nil, err
	}
	canonDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return nil, err
	}
	if err := platform.RestrictPrivatePath(canonDir, true); err != nil {
		return nil, fmt.Errorf("保护本地密钥目录失败: %w", err)
	}
	keyPath := filepath.Join(canonDir, masterKeyFile)
	if info, err := os.Lstat(keyPath); err == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("本地主密钥必须为普通文件")
		}
		if err := platform.RestrictPrivatePath(keyPath, false); err != nil {
			return nil, fmt.Errorf("保护本地主密钥失败: %w", err)
		}
		raw, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("读取本地主密钥失败: %w", err)
		}
		return decodeMasterKey(string(raw))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取本地主密钥失败: %w", err)
	}

	if _, err := os.Stat(filepath.Join(canonDir, "wingsh.db")); err == nil {
		return nil, errors.New("已有数据库缺少原加密密钥；请恢复对应的 master.key")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("生成本地主密钥失败: %w", err)
	}
	if err := writeMasterKeyFile(keyPath, key); err != nil {
		clear(key)
		return nil, err
	}
	return key, nil
}

func decodeMasterKey(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(key) != 32 {
		return nil, errors.New("本地主密钥格式无效")
	}
	return key, nil
}

func writeMasterKeyFile(path string, key []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".master.key-*")
	if err != nil {
		return fmt.Errorf("创建本地主密钥临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := platform.RestrictPrivatePath(tmpPath, false); err != nil {
		tmp.Close()
		return fmt.Errorf("设置本地主密钥权限失败: %w", err)
	}
	payload := base64.StdEncoding.EncodeToString(key) + "\n"
	if _, err := tmp.WriteString(payload); err != nil {
		tmp.Close()
		return fmt.Errorf("写入本地主密钥失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("同步本地主密钥失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭本地主密钥失败: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("保存本地主密钥失败: %w", err)
	}
	cleanup = false
	return platform.RestrictPrivatePath(path, false)
}

func Cipher(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("审计密钥必须为 32 字节")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
