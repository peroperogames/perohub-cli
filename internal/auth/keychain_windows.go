//go:build windows

package auth

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// windowsDPAPIBackend 在 Windows 上用当前用户 DPAPI（CryptProtectData）加密凭据后落盘，
// 防止同机其他用户读取明文令牌；设置 PEROHUB_STORE_BACKEND=file 时可回退明文文件以便调试。
type windowsDPAPIBackend struct {
	raw *FileStoreBackend
}

func defaultBackend(dir string) StoreBackend {
	fb := &FileStoreBackend{Dir: dir}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PEROHUB_STORE_BACKEND")), "file") {
		return fb
	}
	return &windowsDPAPIBackend{raw: fb}
}

func (b *windowsDPAPIBackend) Read(key string) ([]byte, error) {
	enc, err := b.raw.Read(key)
	if err != nil {
		return nil, err
	}
	if len(enc) > 0 && enc[0] == '{' {
		return enc, nil
	}
	return dpapiUnprotect(enc)
}

func (b *windowsDPAPIBackend) Write(key string, data []byte) error {
	enc, err := dpapiProtect(data)
	if err != nil {
		return b.raw.Write(key, data)
	}
	return b.raw.Write(key, enc)
}

func (b *windowsDPAPIBackend) Delete(key string) error {
	return b.raw.Delete(key)
}

func (b *windowsDPAPIBackend) ListKeys(prefix string) ([]string, error) {
	return b.raw.ListKeys(prefix)
}

func dpapiProtect(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, nil
	}
	var inBlob windows.DataBlob
	inBlob.Size = uint32(len(plain))
	inBlob.Data = &plain[0]
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, nil, 0, nil, 0, &outBlob); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	out := make([]byte, outBlob.Size)
	copy(out, unsafe.Slice(outBlob.Data, outBlob.Size))
	return out, nil
}

func dpapiUnprotect(cipher []byte) ([]byte, error) {
	if len(cipher) == 0 {
		return nil, nil
	}
	var inBlob windows.DataBlob
	inBlob.Size = uint32(len(cipher))
	inBlob.Data = &cipher[0]
	var outBlob windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, nil, 0, nil, 0, &outBlob); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	out := make([]byte, outBlob.Size)
	copy(out, unsafe.Slice(outBlob.Data, outBlob.Size))
	return out, nil
}
