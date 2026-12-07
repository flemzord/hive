package main

import (
	"errors"
	"os"
	"syscall"

	"github.com/formancehq/slack-agent/internal/fileacl"
	"golang.org/x/sys/unix"
)

func validatePrivateFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !privateUnixFile(info) {
		return errors.New("fichier privé et régulier requis")
	}
	return checkPrivateUnixACL(file, info)
}

func checkPrivateUnixACL(file *os.File, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("propriétaire macOS non autorisé")
	}
	return fileacl.RequireEmpty(file)
}
