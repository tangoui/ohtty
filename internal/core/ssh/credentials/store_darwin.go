package credentials

import (
	"errors"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

type keychain struct {
	name string
	ref  uintptr
}

type migratingKeychain struct {
	keychain
	legacy keychain
}

func System(profile string, oldRoot ...string) Store {
	legacyProfile := profile
	if len(oldRoot) > 0 && oldRoot[0] != "" {
		legacyProfile = oldRoot[0]
	}
	return keychainForProfile(0, profile, legacyProfile)
}

func keychainForProfile(ref uintptr, root, legacyRoot string) migratingKeychain {
	return migratingKeychain{
		keychain: keychain{name: "com.ohtty.desktop.ssh." + root, ref: ref},
		legacy:   keychain{name: "com.ohssh.desktop.ssh." + legacyRoot, ref: ref},
	}
}

func (k migratingKeychain) Read(id string) (string, error) {
	value, err := k.keychain.Read(id)
	if !errors.Is(err, ErrMissing) {
		return value, err
	}
	value, err = k.legacy.Read(id)
	if errors.Is(err, ErrAccess) {
		return "", i18n.NewError("backend.keychainLegacyPrompt")
	}
	if err != nil {
		return "", err
	}
	// Add only. An explicit credential save may have won the race.
	if api := security(); api != nil {
		if status := k.keychain.add(api, id, value); status == -25299 {
			return k.keychain.Read(id)
		}
	}
	return value, nil
}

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
	status := api.find(k.ref, uint32(len(k.name)), k.name, uint32(len(id)), id, &size, &data, nil)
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
		return i18n.NewError("backend.credentialInvalid")
	}
	var item uintptr
	status := api.find(k.ref, uint32(len(k.name)), k.name, uint32(len(id)), id, nil, nil, &item)
	if status == -25300 {
		return keychainStatus(k.add(api, id, value))
	}
	if status != 0 {
		return keychainStatus(status)
	}
	defer api.release(item)
	return keychainStatus(api.modify(item, 0, uint32(len(value)), value))
}

func (k keychain) add(api *keychainAPI, id, value string) int32 {
	return api.add(k.ref, uint32(len(k.name)), k.name, uint32(len(id)), id, uint32(len(value)), value, nil)
}

func (k keychain) Delete(id string) error {
	api := security()
	if api == nil {
		return ErrUnavailable
	}
	var item uintptr
	status := api.find(k.ref, uint32(len(k.name)), k.name, uint32(len(id)), id, nil, nil, &item)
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
	case -25293, -25308, -128:
		return ErrAccess
	default:
		return ErrUnavailable
	}
}
