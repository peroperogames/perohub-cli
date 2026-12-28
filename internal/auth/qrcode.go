package auth

import (
	"fmt"
	"os"
	"path/filepath"

	qrcode "github.com/skip2/go-qrcode"
)

// RenderQRCodeText 将 URL 渲染为终端可直接扫描的紧凑 UTF-8 半块二维码。
func RenderQRCodeText(content string) (string, error) {
	qr, err := qrcode.New(content, qrcode.Low)
	if err != nil {
		return "", fmt.Errorf("生成二维码失败: %w", err)
	}
	return qr.ToSmallString(false), nil
}

// WriteQRCodePNG 将 URL 渲染为 PNG 二维码文件（供远程 OpenChamber/非技术同事展示）。
func WriteQRCodePNG(content, outPath string, size int) error {
	if size <= 0 {
		size = 320
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	return qrcode.WriteFile(content, qrcode.Medium, size, outPath)
}
