package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const genericCredential = 1
const persistOnThisComputer = 2
const maxCredentialBytes = 2560

var (
	advapi     = windows.NewLazySystemDLL("advapi32.dll")
	credRead   = advapi.NewProc("CredReadW")
	credWrite  = advapi.NewProc("CredWriteW")
	credDelete = advapi.NewProc("CredDeleteW")
	credFree   = advapi.NewProc("CredFree")
)

// Layout of Win32 CREDENTIALW.
type windowsCredential struct {
	flags, kind           uint32
	target, comment       *uint16
	lastWritten           windows.Filetime
	byteCount             uint32
	blob                  *byte
	persist, attrCount    uint32
	attributes            unsafe.Pointer
	targetAlias, userName *uint16
}

type windowsCredentialStore struct{ target *uint16 }

func newCredentialStore(data string) credentialStore {
	if resolved, err := filepath.EvalSymlinks(data); err == nil {
		data = resolved
	}
	scope := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(data))))
	target, _ := windows.UTF16PtrFromString(fmt.Sprintf("Yunxianxia.Cloudflare.%x", scope))
	return windowsCredentialStore{target: target}
}

func (s windowsCredentialStore) load() (rememberedCredential, error) {
	var credential *windowsCredential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(s.target)), genericCredential, 0, uintptr(unsafe.Pointer(&credential)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return rememberedCredential{}, nil
		}
		return rememberedCredential{}, errors.New("无法读取 Windows 凭据管理器")
	}
	defer credFree.Call(uintptr(unsafe.Pointer(credential)))
	var saved rememberedCredential
	if credential.byteCount == 0 || credential.byteCount > maxCredentialBytes || credential.blob == nil ||
		json.Unmarshal(unsafe.Slice(credential.blob, int(credential.byteCount)), &saved) != nil || saved.Token == "" {
		return rememberedCredential{}, errors.New("已保存的账户凭据无法读取")
	}
	return saved, nil
}

func (s windowsCredentialStore) save(saved rememberedCredential) error {
	data, err := json.Marshal(saved)
	if err != nil || len(data) > maxCredentialBytes {
		return errors.New("账户凭据无法保存")
	}
	defer clear(data)
	credential := windowsCredential{
		kind: genericCredential, target: s.target, byteCount: uint32(len(data)),
		blob: &data[0], persist: persistOnThisComputer,
	}
	if ok, _, _ := credWrite.Call(uintptr(unsafe.Pointer(&credential)), 0); ok == 0 {
		return errors.New("无法写入 Windows 凭据管理器")
	}
	return nil
}

func (s windowsCredentialStore) remove() error {
	ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(s.target)), genericCredential, 0)
	if ok == 0 && !errors.Is(err, windows.ERROR_NOT_FOUND) {
		return errors.New("无法清除 Windows 凭据，请重试")
	}
	return nil
}
