package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/formancehq/slack-agent/internal/storage"
)

func openDatabase(path string, initialize bool) (*sql.DB, func(), error) {
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, nil, errors.New("répertoire SQLite indisponible")
	}
	keep := false
	defer func() {
		if !keep {
			_ = directory.Close()
		}
	}()
	info, err := directory.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, nil, errors.New("répertoire SQLite privé requis")
	}
	if err := syscall.Flock(int(directory.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, nil, errors.New("verrou exclusif SQLite indisponible")
	}
	info, err = os.Lstat(path)
	switch {
	case err == nil:
		stat := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || stat.Nlink != 1 || info.Mode().Perm()&0o077 != 0 {
			return nil, nil, errors.New("fichier SQLite privé et régulier requis")
		}
	case errors.Is(err, os.ErrNotExist) && initialize:
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if createErr != nil {
			return nil, nil, errors.New("création du fichier SQLite impossible")
		}
		if err := file.Close(); err != nil {
			return nil, nil, errors.New("fermeture du fichier SQLite impossible")
		}
	default:
		return nil, nil, errors.New("fichier SQLite indisponible")
	}
	db, err := storage.Open(path, false)
	if err != nil {
		return nil, nil, errors.New("initialisation de SQLite impossible")
	}
	keep = true
	return db, func() {
		_ = db.Close()
		_ = directory.Close()
	}, nil
}
