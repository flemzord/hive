package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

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

func prepareBackupCleanup(ctx context.Context, dir *os.File, source string) (func(string) error, error) {
	protected, err := protectedBackupFiles(source)
	if err != nil {
		return nil, errors.New("vérification de la source SQLite impossible")
	}
	if err := removeInterruptedBackups(ctx, dir, source, protected); err != nil {
		return nil, err
	}
	return func(name string) error { return discardBackupPreparation(dir, name, protected) }, nil
}
