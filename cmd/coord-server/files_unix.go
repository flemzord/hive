//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

func localStoragePath(path string) bool { return path != "/" }

func openPrivateDirectory(path string) (*os.File, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		_ = dir.Close()
		return nil, errors.New("répertoire privé requis")
	}
	if err := checkPrivateUnixACL(dir, info); err != nil {
		_ = dir.Close()
		return nil, err
	}
	return dir, nil
}

func privateUnixFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && stat.Nlink == 1 && info.Mode().Perm()&0o077 == 0
}

func lockDatabaseDirectory(dir *os.File) (func(), error) {
	return func() {}, unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func openBackupLock(path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := lock.Stat()
	if err != nil || !privateUnixFile(info) {
		_ = lock.Close()
		return nil, errors.New("fichier de verrouillage privé et régulier requis")
	}
	if err := checkPrivateUnixACL(lock, info); err != nil {
		_ = lock.Close()
		return nil, err
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func syncBackupDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func publishBackup(dir *os.File, staging, published string) error {
	if err := os.Rename(staging, published); err != nil {
		return errors.New("publication de la sauvegarde impossible")
	}
	if err := dir.Sync(); err != nil {
		_ = os.Rename(published, staging)
		_ = dir.Sync()
		return errors.New("synchronisation de la sauvegarde publiée impossible")
	}
	return nil
}

func notifyBackupSignal(requests chan os.Signal) func() {
	signal.Notify(requests, syscall.SIGUSR1)
	return func() { signal.Stop(requests) }
}
