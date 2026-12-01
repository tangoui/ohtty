package credentials

import (
	"errors"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type keychain string

func System(profile string) Store { return keychain("com.ohssh.desktop.ssh." + profile) }

var security = sync.OnceValue(func() *keychainAPI {
	lib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_LAZY)
	if err != nil {
		return nil
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY)
	if err != nil {
		return nil
	}
	api := &keychainAPI{}
	purego.RegisterLibFunc(&api.find, lib, "SecKeychainFindGenericPassword")
	purego.RegisterLibFunc(&api.add, lib, "SecKeychainAddGenericPassword")
	purego.RegisterLibFunc(&api.modify, lib, "SecKeychainItemModifyAttributesAndData")
	purego.RegisterLibFunc(&api.remove, lib, "SecKeychainItemDelete")
	purego.RegisterLibFunc(&api.free, lib, "SecKeychainItemFreeContent")
	purego.RegisterLibFunc(&api.release, cf, "CFRelease")
	return api
})

type keychainAPI struct {
	find    func(uintptr, uint32, string, uint32, string, *uint32, *unsafe.Pointer, *uintptr) int32
	add     func(uintptr, uint32, string, uint32, string, uint32, string, *uintptr) int32
	modify  func(uintptr, uintptr, uint32, string) int32
	remove  func(uintptr) int32
	free    func(uintptr, unsafe.Pointer) int32
	release func(uintptr)
}

func (k keychain) Read(id string) (string, error) {
	api := security()
	if api == nil {
		return "", ErrUnavailable
	}
	var size uint32
	var data unsafe.Pointer
	status := api.find(0, uint32(len(k)), string(k), uint32(len(id)), id, &size, &data, nil)
	if status != 0 {
		return "", keychainStatus(status)
	}
	defer api.free(0, data)
	return string(unsafe.Slice((*byte)(data), size)), nil
}

func (k keychain) Save(id, value string) error {
	api := security()
	if api == nil {
		return ErrUnavailable
	}
	if strings.ContainsRune(value, 0) || len(value) > 8192 {
		return errors.New("凭据包含不可用字符或过长")
	}
	var item uintptr
	status := api.find(0, uint32(len(k)), string(k), uint32(len(id)), id, nil, nil, &item)
	if status == -25300 {
		return keychainStatus(api.add(0, uint32(len(k)), string(k), uint32(len(id)), id, uint32(len(value)), value, nil))
	}
	if status != 0 {
		return keychainStatus(status)
	}
	defer api.release(item)
	return keychainStatus(api.modify(item, 0, uint32(len(value)), value))
}

func (k keychain) Delete(id string) error {
	api := security()
	if api == nil {
		return ErrUnavailable
	}
	var item uintptr
	status := api.find(0, uint32(len(k)), string(k), uint32(len(id)), id, nil, nil, &item)
	if status == -25300 {
		return nil
	}
	if status != 0 {
		return keychainStatus(status)
	}
	defer api.release(item)
	return keychainStatus(api.remove(item))
}

func keychainStatus(status int32) error {
	switch status {
	case 0:
		return nil
	case -25300:
		return ErrMissing
	default:
		return ErrUnavailable
	}
}
