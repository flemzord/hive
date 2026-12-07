// Package fileacl checks native file ACLs that Unix modes do not represent.
package fileacl

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const aclTypeExtended = 0x100

type darwinACLAPI struct {
	getFD     func(int32, int32) uintptr
	init      func(int32) uintptr
	free      func(uintptr) int32
	size      func(uintptr) int
	errno     func() *int32
	emptySize int
}

var loadDarwinACLAPI = sync.OnceValues(func() (darwinACLAPI, error) {
	var api darwinACLAPI
	handle, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return api, err
	}
	for _, entry := range []struct {
		name string
		fn   any
	}{
		{"acl_get_fd_np", &api.getFD},
		{"acl_init", &api.init},
		{"acl_free", &api.free},
		{"acl_size", &api.size},
		{"__error", &api.errno},
	} {
		symbol, err := purego.Dlsym(handle, entry.name)
		if err != nil {
			_ = purego.Dlclose(handle)
			return darwinACLAPI{}, err
		}
		purego.RegisterFunc(entry.fn, symbol)
	}
	if empty := api.init(0); empty != 0 {
		api.emptySize = api.size(empty)
		_ = api.free(empty)
	}
	if api.emptySize <= 0 {
		_ = purego.Dlclose(handle)
		return darwinACLAPI{}, errors.New("vérification ACL macOS indisponible")
	}
	return api, nil
})

// RequireEmpty refuses a file or directory with an extended macOS ACL.
func RequireEmpty(file *os.File) error {
	api, err := loadDarwinACLAPI()
	if err != nil {
		return err
	}
	// The Darwin mode does not include extended ACL grants. Query the actual
	// opened file. Apple's acl_get_fd_np reports ENOENT when no ACL is set.
	runtime.LockOSThread()
	errno := api.errno()
	*errno = 0
	acl := api.getFD(int32(file.Fd()), aclTypeExtended)
	code := syscall.Errno(*errno)
	runtime.UnlockOSThread()
	if acl == 0 {
		if code == unix.ENOENT {
			return nil
		}
		return errors.New("lecture de l’ACL macOS impossible")
	}
	defer api.free(acl)
	if api.size(acl) != api.emptySize {
		return errors.New("ACL étendue macOS non autorisée")
	}
	return nil
}
