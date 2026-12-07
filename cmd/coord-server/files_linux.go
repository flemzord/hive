package main

import (
	"errors"
	"os"
)

func validatePrivateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !privateUnixFile(info) {
		return errors.New("fichier privé et régulier requis")
	}
	return nil
}

// The Linux ACL mask is already represented by the checked group mode bits.
func checkPrivateUnixACL(*os.File, os.FileInfo) error { return nil }
