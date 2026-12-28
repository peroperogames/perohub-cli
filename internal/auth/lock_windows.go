//go:build windows

package auth

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ProcessLock 表示跨进程排他文件锁（Windows 使用 LockFileEx）。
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
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("获取 Windows 文件锁失败: %w", err)
	}
	return &ProcessLock{file: f}, nil
}

// Release 释放跨进程排他锁并关闭句柄。
func (l *ProcessLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	var ol windows.Overlapped
	err1 := windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &ol)
	err2 := l.file.Close()
	l.file = nil
	if err1 != nil {
		return err1
	}
	return err2
}
