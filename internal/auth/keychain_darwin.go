//go:build darwin

package auth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
)

// macOSKeychainBackend 将完整凭据写入 macOS Keychain，磁盘仅保留不含 Token 的索引占位以支持多账号枚举；
// 若未找到 security 命令或显式设置 PEROHUB_STORE_BACKEND=file，则回退到 0600 原子文件存储。
type macOSKeychainBackend struct {
	service  string
	fallback *FileStoreBackend
}

func defaultBackend(dir string) StoreBackend {
	fb := &FileStoreBackend{Dir: dir}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PEROHUB_STORE_BACKEND")), "file") {
		return fb
	}
	if _, err := exec.LookPath("security"); err != nil {
		return fb
	}
	return &macOSKeychainBackend{service: "perohub-cli", fallback: fb}
}

func (k *macOSKeychainBackend) Read(key string) ([]byte, error) {
	out, err := exec.Command("security", "find-generic-password", "-a", key, "-s", k.service, "-w").Output()
	if err == nil {
		decoded, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
		if dErr == nil {
			return decoded, nil
		}
	}
	return k.fallback.Read(key)
}

func (k *macOSKeychainBackend) Write(key string, data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	if err := exec.Command("security", "add-generic-password", "-U", "-a", key, "-s", k.service, "-w", encoded).Run(); err == nil {
		// Keychain 写入成功：磁盘仅存不含 Token 的脱敏索引占位，防止明文落盘
		var meta StoredCredential
		if json.Unmarshal(data, &meta) == nil {
			meta.Token = ""
			if redacted, mErr := json.MarshalIndent(meta, "", "  "); mErr == nil {
				return k.fallback.Write(key, redacted)
			}
		}
		return k.fallback.Write(key, []byte("{}"))
	}
	return k.fallback.Write(key, data)
}

func (k *macOSKeychainBackend) Delete(key string) error {
	_ = exec.Command("security", "delete-generic-password", "-a", key, "-s", k.service).Run()
	return k.fallback.Delete(key)
}

func (k *macOSKeychainBackend) ListKeys(prefix string) ([]string, error) {
	return k.fallback.ListKeys(prefix)
}
