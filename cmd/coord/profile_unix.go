//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func validateFile(f *os.File, mode fs.FileMode, dir bool) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || fi.Mode().Perm() != mode ||
		(dir && !fi.IsDir()) || (!dir && (!fi.Mode().IsRegular() || st.Nlink != 1)) {
		return errors.New("unsafe profile")
	}
	return validateProfileACL(f)
}

func lockProfileFile(root *os.Root, name string) (func(), error) {
	f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err := validateFile(f, 0600, false); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("profile is in use: %w", err)
	}
	return func() { _ = f.Close() }, nil
}
