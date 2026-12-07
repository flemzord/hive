package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/formancehq/slack-agent/internal/storage"
)

func openDatabase(path string, initialize bool) (*sql.DB, func(), error) {
	directory, err := openPrivateDirectory(filepath.Dir(path))
	if err != nil {
		return nil, nil, errors.New("répertoire SQLite privé requis")
	}
	keep := false
	defer func() {
		if !keep {
			_ = directory.Close()
		}
	}()
	unlock, err := lockDatabaseDirectory(directory)
	if err != nil {
		return nil, nil, errors.New("verrou exclusif SQLite indisponible")
	}
	defer func() {
		if !keep {
			unlock()
		}
	}()
	err = validatePrivateFile(path)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist) && initialize:
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if createErr != nil {
			return nil, nil, errors.New("création du fichier SQLite impossible")
		}
		if err := file.Close(); err != nil {
			return nil, nil, errors.New("fermeture du fichier SQLite impossible")
		}
		if err := validatePrivateFile(path); err != nil {
			return nil, nil, errors.New("fichier SQLite privé et régulier requis")
		}
	case errors.Is(err, os.ErrNotExist):
		return nil, nil, errors.New("fichier SQLite indisponible")
	default:
		return nil, nil, errors.New("fichier SQLite privé et régulier requis")
	}
	db, err := storage.Open(path, false)
	if err != nil {
		return nil, nil, errors.New("initialisation de SQLite impossible")
	}
	keep = true
	return db, func() {
		_ = db.Close()
		unlock()
		_ = directory.Close()
	}, nil
}
