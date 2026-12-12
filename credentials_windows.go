//go:build windows

package main

import (
	"errors"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	deepSeekCredentialTarget = "ReplayPartyAnalyzer/DeepSeek/api.deepseek.com"
	legacyDeepSeekTarget     = "DotaReplayAnalyzer/DeepSeek/api.deepseek.com"
	noLegacyDeepSeekTarget   = "ReplayPartyAnalyzer/DeepSeek/disable-inheritance"
	credTypeGeneric          = 1
	credPersistLocalMachine  = 2
	credNotFound             = syscall.Errno(1168)
	maxCredentialBlob        = 2560
)

func loadDeepSeekKey(read func(string) (string, error)) (key string, inherited bool, err error) {
	key, err = read(deepSeekCredentialTarget)
	if key != "" || err != nil {
		return key, false, err
	}
	optOut, err := read(noLegacyDeepSeekTarget)
	if optOut != "" || err != nil {
		return "", false, err
	}
	key, err = read(legacyDeepSeekTarget)
	return key, key != "" && err == nil, err
}

var (
	credentialDLL = syscall.NewLazyDLL("advapi32.dll")
	credRead      = credentialDLL.NewProc("CredReadW")
	credWrite     = credentialDLL.NewProc("CredWriteW")
	credDelete    = credentialDLL.NewProc("CredDeleteW")
	credFree      = credentialDLL.NewProc("CredFree")
)

type windowsCredential struct {
	Flags, Type             uint32
	TargetName, Comment     *uint16
	LastWritten             syscall.Filetime
	BlobSize                uint32
	Blob                    *byte
	Persist, AttributeCount uint32
	Attributes              unsafe.Pointer
	TargetAlias, UserName   *uint16
}

func readCredential(target string) (string, error) {
	var entry *windowsCredential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(utf16(target))), credTypeGeneric, 0, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		if errors.Is(err, credNotFound) {
			return "", nil
		}
		return "", errors.New("无法从 Windows 凭据管理器读取密钥。")
	}
	defer credFree.Call(uintptr(unsafe.Pointer(entry)))
	if entry.Blob == nil || entry.BlobSize == 0 || entry.BlobSize > maxCredentialBlob {
		return "", errors.New("本机凭据格式无效，请重新保存密钥。")
	}
	return string(unsafe.Slice(entry.Blob, int(entry.BlobSize))), nil
}

func writeCredential(target, key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > maxCredentialBlob || strings.ContainsAny(key, "\r\n\x00") {
		return errors.New("请输入有效的 API Key。")
	}
	blob := []byte(key)
	defer clear(blob)
	entry := windowsCredential{
		Type: credTypeGeneric, TargetName: utf16(target), UserName: utf16("DeepSeek"),
		Persist: credPersistLocalMachine, BlobSize: uint32(len(blob)), Blob: &blob[0],
	}
	ok, _, _ := credWrite.Call(uintptr(unsafe.Pointer(&entry)), 0)
	runtime.KeepAlive(blob)
	if ok == 0 {
		return errors.New("无法将密钥保存到 Windows 凭据管理器。")
	}
	return nil
}

func deleteCredential(target string) error {
	ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(utf16(target))), credTypeGeneric, 0)
	if ok == 0 && !errors.Is(err, credNotFound) {
		return errors.New("无法从 Windows 凭据管理器移除密钥。")
	}
	return nil
}
