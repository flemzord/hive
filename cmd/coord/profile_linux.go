package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const tmpfsMagic = 0x01021994

// POSIX ACL masks are already reflected in the file mode checked by validateFile.
func validateProfileACL(*os.File) error { return nil }

type linuxProfile struct {
	root *os.Root
	name string
}

func openProfile(directory, name string) (profileStore, error) {
	name, err := validatedProfileName(name)
	if err != nil || !filepath.IsAbs(directory) {
		return nil, errors.New("profile path is invalid")
	}
	base, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if err := validateRuntime(base); err != nil {
		return nil, err
	}
	if err := base.Mkdir("coord", 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	root, err := base.OpenRoot("coord")
	if err != nil {
		return nil, err
	}
	if err := validateRuntime(root); err != nil {
		_ = root.Close()
		return nil, err
	}
	return linuxProfile{root: root, name: name + ".json"}, nil
}

func validateRuntime(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	if err := validateFile(f, 0700, true); err != nil {
		return err
	}
	var storage syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &storage); err != nil {
		return err
	}
	if storage.Type != tmpfsMagic {
		return errors.New("profile requires tmpfs")
	}
	return nil
}

func (s linuxProfile) load() (profile, error) {
	var p profile
	f, err := s.root.OpenFile(s.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	defer f.Close()
	if err := validateFile(f, 0600, false); err != nil {
		return p, err
	}
	data, err := io.ReadAll(io.LimitReader(f, requestLimit+1))
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	return p, err
}

func (s linuxProfile) save(p profile) error {
	temp := ".new-" + rand.Text()
	f, err := s.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer s.root.Remove(temp)
	if err := errors.Join(json.NewEncoder(f).Encode(p), f.Close()); err != nil {
		return err
	}
	return s.root.Rename(temp, s.name)
}

func (s linuxProfile) lock() (func(), error) {
	return lockProfileFile(s.root, s.name+".lock")
}

func (s linuxProfile) close() { _ = s.root.Close() }
