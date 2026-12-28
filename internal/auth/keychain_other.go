//go:build !darwin && !windows

package auth

// defaultBackend 在 Linux / 无头容器（如 OpenChamber）中默认使用 0600 原子文件后端。
func defaultBackend(dir string) StoreBackend {
	return &FileStoreBackend{Dir: dir}
}
