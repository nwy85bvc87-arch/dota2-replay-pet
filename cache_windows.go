//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"unsafe"
)

var lockFileEx = kernel32.NewProc("LockFileEx")

func lockApplicationCache(root string, exclusive bool) (*os.File, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, problem("disk", "无法创建本机缓存目录。")
	}
	attrs, err := syscall.GetFileAttributes(utf16(root))
	if err != nil || attrs&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, problem("disk", "无法安全访问本机缓存目录。")
	}
	path := filepath.Join(root, "cache.lock")
	handle, err := syscall.CreateFile(utf16(path), syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, problem("disk", "无法打开本机缓存锁。")
	}
	const failImmediately = 1
	const exclusiveLock = 2
	flags := uintptr(failImmediately)
	if exclusive {
		flags |= exclusiveLock
	}
	var data syscall.Overlapped
	ok, _, err := lockFileEx.Call(uintptr(handle), flags, 0, 1, 0, uintptr(unsafe.Pointer(&data)))
	if ok == 0 {
		_ = syscall.CloseHandle(handle)
		if errors.Is(err, syscall.Errno(33)) || errors.Is(err, syscall.ERROR_IO_PENDING) {
			if exclusive {
				return nil, problem("busy", "其他窗口正在使用本地缓存，请在分析结束后再清空。")
			}
			return nil, problem("busy", "本地缓存正在清空，请稍后重试。")
		}
		return nil, problem("disk", "无法锁定本机缓存。")
	}
	return os.NewFile(uintptr(handle), path), nil
}

func clearLocalCache(root string) (int, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return 0, problem("disk", "无法确认本机缓存路径。")
	}
	lock, err := lockApplicationCache(root, true)
	if err != nil {
		return 0, err
	}
	defer lock.Close()

	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, problem("disk", "无法读取本机缓存目录。")
	}
	removed, failures := 0, 0
	for _, entry := range entries {
		name := entry.Name()
		history := isLastResultFile(name)
		id, _ := strconv.ParseUint(name, 10, 64)
		if !history && name != "art" && (id == 0 || strconv.FormatUint(id, 10) != name) {
			continue
		}
		path := filepath.Join(root, name)
		attributes, err := syscall.GetFileAttributes(utf16(path))
		switch {
		case os.IsNotExist(err):
			continue
		case err != nil, attributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0:
			failures++
		case history && !entry.IsDir():
			if err := os.Remove(path); err != nil {
				failures++
			} else {
				removed++
			}
		case history:
			continue
		case !entry.IsDir():
			continue
		default:
			if err := os.RemoveAll(path); err != nil {
				failures++
			} else {
				removed++
			}
		}
	}
	if failures != 0 {
		return removed, problem("disk", "有些缓存无法清除。请关闭正在占用文件的程序后重试。")
	}
	return removed, nil
}
