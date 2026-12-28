//go:build unix

package auth

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ProcessLock 表示跨进程排他文件锁（Unix 使用 flock）。
type ProcessLock struct {
	file *os.File
}

// AcquireProcessLock 获取指定锁文件的跨进程排他锁。
func AcquireProcessLock(lockPath string) (*ProcessLock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, fmt.Errorf("创建锁目录失败: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开锁文件失败: %w", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("获取文件锁失败: %w", err)
	}
	return &ProcessLock{file: f}, nil
}

// Release 释放跨进程排他锁并关闭句柄。
func (l *ProcessLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	err1 := unix.Flock(int(l.file.Fd()), unix.LOCK_UN)
	err2 := l.file.Close()
	l.file = nil
	if err1 != nil {
		return err1
	}
	return err2
}
