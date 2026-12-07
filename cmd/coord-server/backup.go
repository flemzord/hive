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
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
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
	backupDir, err := os.Open(directory)
	if err != nil {
		return errors.New("répertoire de sauvegarde privé requis")
	}
	defer backupDir.Close()
	info, err := backupDir.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return errors.New("répertoire de sauvegarde privé requis")
	}
	lock, err := os.OpenFile(filepath.Join(directory, ".backup.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return errors.New("verrou exclusif de sauvegarde indisponible")
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("verrou exclusif de sauvegarde indisponible")
	}
	databasePath, err = filepath.EvalSymlinks(databasePath)
	if err != nil {
		return errors.New("ouverture de la source SQLite impossible")
	}
	protected, err := protectedBackupFiles(databasePath)
	if err != nil {
		return errors.New("vérification de la source SQLite impossible")
	}
	if err := removeInterruptedBackups(ctx, backupDir, databasePath, protected); err != nil {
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
	defer func() { _ = discardBackupPreparation(backupDir, stageName, protected) }()
	if err := syncBackupPath(marker); err != nil {
		return errors.New("synchronisation du marqueur de préparation impossible")
	}
	if err := syncBackupPath(staging); err != nil {
		return errors.New("synchronisation du répertoire temporaire impossible")
	}
	snapshot := filepath.Join(staging, backupSnapshotName)
	if err := os.WriteFile(snapshot, nil, 0o600); err != nil {
		return errors.New("préparation du fichier SQLite impossible")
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
	if err := syncBackupPath(staging); err != nil {
		return errors.New("synchronisation du répertoire temporaire impossible")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	publishedName := strings.TrimPrefix(stageName, ".")
	published := filepath.Join(directory, publishedName)
	if err := os.Rename(staging, published); err != nil {
		return errors.New("publication de la sauvegarde impossible")
	}
	if err := backupDir.Sync(); err != nil {
		_ = os.Rename(published, staging)
		_ = backupDir.Sync()
		return errors.New("synchronisation de la sauvegarde publiée impossible")
	}
	// The snapshot is already durable. The marker is only needed during preparation.
	if err := os.Remove(filepath.Join(published, backupStagingMarker)); err == nil {
		_ = syncBackupPath(published)
	}
	return nil
}

func protectedBackupFiles(databasePath string) ([]os.FileInfo, error) {
	source, err := os.Stat(databasePath)
	if err != nil {
		return nil, err
	}
	protected := []os.FileInfo{source}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		sidecar, err := os.Stat(databasePath + suffix)
		if err == nil {
			protected = append(protected, sidecar)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return protected, nil
}

// removeInterruptedBackups runs with the backup directory locked and both paths
// resolved. A valid staging name can also be the name of a live data directory.
func removeInterruptedBackups(ctx context.Context, directory *os.File, databasePath string, protected []os.FileInfo) error {
	relativeSource, err := filepath.Rel(directory.Name(), databasePath)
	if err != nil {
		return errors.New("vérification du répertoire source SQLite impossible")
	}
	sourceEntry, _, _ := strings.Cut(relativeSource, string(filepath.Separator))
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return errors.New("lecture du répertoire de sauvegarde impossible")
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() != sourceEntry && isBackupStagingName(entry.Name()) {
			if err := discardBackupPreparation(directory, entry.Name(), protected); err != nil {
				return errors.New("nettoyage d’une sauvegarde interrompue impossible")
			}
		}
	}
	return nil
}

func openBackupEntry(dir *os.File, name string, flags uint64) (*os.File, error) {
	fd, err := unix.Openat2(int(dir.Fd()), name, &unix.OpenHow{
		Flags:   flags | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func discardBackupPreparation(directory *os.File, name string, protected []os.FileInfo) error {
	preparation, err := openBackupEntry(directory, name, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		// In particular, leave mount points and directories on kernels without
		// openat2 alone. This is safe even if a cleanup cannot recover space.
		return nil
	}
	defer preparation.Close()
	if !hasBackupMarker(preparation) {
		return nil
	}
	entries, err := preparation.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !isBackupPreparationFile(preparation, entry.Name(), protected) {
			return nil
		}
	}
	for _, entry := range entries {
		if entry.Name() != backupStagingMarker {
			if err := unix.Unlinkat(int(preparation.Fd()), entry.Name(), 0); err != nil {
				return err
			}
		}
	}
	if err := unix.Unlinkat(int(preparation.Fd()), backupStagingMarker, 0); err != nil {
		return err
	}
	return unix.Unlinkat(int(directory.Fd()), name, unix.AT_REMOVEDIR)
}

func hasBackupMarker(preparation *os.File) bool {
	marker, err := openBackupEntry(preparation, backupStagingMarker, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return false
	}
	defer marker.Close()
	info, err := marker.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(marker, int64(len(backupMarkerContent)+1)))
	return err == nil && string(data) == backupMarkerContent
}

func isBackupPreparationFile(preparation *os.File, name string, protected []os.FileInfo) bool {
	switch name {
	case backupStagingMarker, backupSnapshotName, backupSnapshotName + ".sha256",
		backupSnapshotName + "-journal", backupSnapshotName + "-wal", backupSnapshotName + "-shm":
	default:
		return false
	}
	entry, err := openBackupEntry(preparation, name, unix.O_PATH)
	if err != nil {
		return false
	}
	defer entry.Close()
	info, err := entry.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, source := range protected {
		if os.SameFile(info, source) {
			return false
		}
	}
	return true
}

func isBackupStagingName(name string) bool {
	name, hasPrefix := strings.CutPrefix(name, backupStagingPrefix)
	date, suffix, hasSuffix := strings.Cut(name, "-")
	if !hasPrefix || !hasSuffix {
		return false
	}
	_, dateErr := time.Parse(backupTimestampLayout, date)
	number, suffixErr := strconv.ParseUint(suffix, 10, 32)
	return dateErr == nil && suffixErr == nil && strconv.FormatUint(number, 10) == suffix
}

func backupSQLiteURI(path, mode string) string {
	query := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(100)"}}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}).String()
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
	file, err := os.Open(path)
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
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
