package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/storage"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	backupTimeout         = 30 * time.Second
	backupStagingPrefix   = ".coord-"
	backupTimestampLayout = "20060102T150405.000000000Z"
	backupSnapshotName    = "coord.sqlite"
	backupStagingMarker   = ".coord-staging"
	backupMarkerContent   = "coord SQLite staging v1\n"
)

// The separate command uses the backup lock and a read-only SQLite connection.
// It can therefore run beside the live service on all supported platforms.
func backupCommand(ctx context.Context, cfg config) error {
	sourceDir, err := openPrivateDirectory(filepath.Dir(cfg.DatabasePath))
	if err != nil {
		return errors.New("répertoire SQLite privé requis")
	}
	defer sourceDir.Close()
	if err := validatePrivateFile(cfg.DatabasePath); err != nil {
		return errors.New("fichier SQLite privé et régulier requis")
	}
	telemetry, closeTelemetry, err := coord.NewTelemetry(ctx, cfg.TelemetryURL)
	if err != nil {
		return err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = closeTelemetry(closing)
	}()
	start := time.Now()
	err = backupSQLite(ctx, cfg.DatabasePath, cfg.BackupDirectory)
	telemetry.Storage(ctx, "backup", time.Since(start), err)
	return err
}

func runBackups(ctx context.Context, requests <-chan os.Signal, databasePath, backupDirectory string, record func(context.Context, time.Duration, error)) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-requests:
			if !ok || ctx.Err() != nil {
				return
			}
			start := time.Now()
			err := backupSQLite(ctx, databasePath, backupDirectory)
			record(ctx, time.Since(start), err)
		}
	}
}

func backupSQLite(ctx context.Context, databasePath, directory string) error {
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()

	directory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return errors.New("répertoire de sauvegarde privé requis")
	}
	backupDir, err := openPrivateDirectory(directory)
	if err != nil {
		return errors.New("répertoire de sauvegarde privé requis")
	}
	defer backupDir.Close()
	lock, err := openBackupLock(filepath.Join(directory, ".backup.lock"))
	if err != nil {
		return errors.New("verrou exclusif de sauvegarde indisponible")
	}
	defer lock.Close()
	databasePath, err = filepath.EvalSymlinks(databasePath)
	if err != nil {
		return errors.New("ouverture de la source SQLite impossible")
	}
	if !localStoragePath(databasePath) {
		return errors.New("source SQLite locale requise")
	}
	discard, err := prepareBackupCleanup(ctx, backupDir, databasePath)
	if err != nil {
		return err
	}
	prefix := backupStagingPrefix + time.Now().UTC().Format(backupTimestampLayout) + "-"
	staging, err := os.MkdirTemp(directory, prefix)
	if err != nil {
		return errors.New("préparation de la sauvegarde impossible")
	}
	stageName := filepath.Base(staging)
	marker := filepath.Join(staging, backupStagingMarker)
	if err := os.WriteFile(marker, []byte(backupMarkerContent), 0600); err != nil {
		_ = os.Remove(marker)
		_ = os.Remove(staging)
		return errors.New("création du marqueur de préparation impossible")
	}
	defer func() { _ = discard(stageName) }()
	if err := syncBackupPath(marker); err != nil {
		return errors.New("synchronisation du marqueur de préparation impossible")
	}
	if err := syncBackupDirectory(staging); err != nil {
		return errors.New("synchronisation du répertoire temporaire impossible")
	}
	snapshot := filepath.Join(staging, backupSnapshotName)
	if err := os.WriteFile(snapshot, nil, 0o600); err != nil {
		return errors.New("préparation du fichier SQLite impossible")
	}
	if err := validatePrivateFile(snapshot); err != nil {
		return errors.New("fichier de sauvegarde privé et régulier requis")
	}
	if err := copySQLite(ctx, databasePath, snapshot); err != nil {
		return err
	}
	if err := verifySQLiteBackup(ctx, snapshot); err != nil {
		return err
	}
	digest, err := syncAndHash(ctx, snapshot)
	if err != nil {
		return errors.New("synchronisation du fichier SQLite impossible")
	}
	checksum := fmt.Appendf(nil, "%x  %s\n", digest, backupSnapshotName)
	checksumPath := snapshot + ".sha256"
	if err := os.WriteFile(checksumPath, checksum, 0o600); err != nil {
		return errors.New("écriture de l’empreinte impossible")
	}
	if err := syncBackupPath(checksumPath); err != nil {
		return errors.New("synchronisation de l’empreinte impossible")
	}
	if err := syncBackupDirectory(staging); err != nil {
		return errors.New("synchronisation du répertoire temporaire impossible")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	publishedName := strings.TrimPrefix(stageName, ".")
	published := filepath.Join(directory, publishedName)
	if err := publishBackup(backupDir, staging, published); err != nil {
		return err
	}
	// The snapshot is already durable. The marker is only needed during preparation.
	if err := os.Remove(filepath.Join(published, backupStagingMarker)); err == nil {
		_ = syncBackupDirectory(published)
	}
	return nil
}

func backupSQLiteURI(path, mode string) string {
	query := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(100)"}}
	return storage.FileURI(path, query)
}

func copySQLite(ctx context.Context, sourcePath, snapshotPath string) error {
	// A separate source connection lets SQLite release its WAL reader lock
	// between steps while the service keeps its writer available.
	source, err := sql.Open("sqlite", backupSQLiteURI(sourcePath, "ro"))
	if err != nil {
		return errors.New("ouverture de la source SQLite impossible")
	}
	defer source.Close()
	conn, err := source.Conn(ctx)
	if err != nil {
		return errors.New("connexion de sauvegarde SQLite indisponible")
	}
	defer conn.Close()

	err = conn.Raw(func(driverConn any) (result error) {
		source, ok := driverConn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("API de sauvegarde SQLite indisponible")
		}
		copy, err := source.NewBackup(backupSQLiteURI(snapshotPath, "rw"))
		if err != nil {
			return err
		}
		defer func() {
			result = errors.Join(result, copy.Finish())
		}()
		for ctx.Err() == nil {
			more, err := copy.Step(64)
			if err == nil {
				if !more {
					return nil
				}
				continue
			}
			sqlErr, ok := errors.AsType[*sqlite.Error](err)
			if !ok || (sqlErr.Code()&0xff != sqlite3.SQLITE_BUSY && sqlErr.Code()&0xff != sqlite3.SQLITE_LOCKED) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(25 * time.Millisecond):
			}
		}
		return ctx.Err()
	})
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("copie SQLite impossible")
	}
	return nil
}

func verifySQLiteBackup(ctx context.Context, snapshotPath string) error {
	db, err := sql.Open("sqlite", backupSQLiteURI(snapshotPath, "rw"))
	if err != nil {
		return errors.New("ouverture de la sauvegarde impossible")
	}
	defer db.Close()

	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil || mode != "delete" {
		return errors.New("la sauvegarde SQLite doit être autonome")
	}
	if !hasSQLiteSchema(ctx, db) {
		return errors.New("schéma de coordination absent de la sauvegarde")
	}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("intégrité SQLite de la sauvegarde invalide")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return errors.New("vérification des références SQLite impossible")
	}
	defer rows.Close()
	if rows.Next() || rows.Err() != nil {
		return errors.New("références SQLite de la sauvegarde invalides")
	}
	return nil
}

func syncAndHash(ctx context.Context, path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	hash := sha256.New()
	buffer := make([]byte, 64*1024)
	for ctx.Err() == nil {
		count, err := file.Read(buffer)
		_, _ = hash.Write(buffer[:count])
		if err == io.EOF {
			return hash.Sum(nil), file.Sync()
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, ctx.Err()
}

func syncBackupPath(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
