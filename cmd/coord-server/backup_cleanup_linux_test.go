package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSQLiteBackupCleansInterruptedStagingOnlyWithExclusiveLock(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(directory, "live.sqlite")
	source, release, err := openDatabase(sourcePath, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if err := migrate(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if err := backupSQLite(t.Context(), sourcePath, directory); err != nil {
		t.Fatal(err)
	}
	snapshots, err := filepath.Glob(filepath.Join(directory, "coord-*", "coord.sqlite.sha256"))
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("expected a verified snapshot, got %v (%v)", snapshots, err)
	}

	// Reproduce a live worker holding its lock and writing its staging file.
	active, err := os.Open(filepath.Join(directory, ".backup.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	if err := syscall.Flock(int(active.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	interrupted, err := os.MkdirTemp(directory, ".coord-20300102T150405.001122334Z-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(interrupted, "coord.sqlite"), []byte("snapshot partiel"), 0600); err != nil {
		t.Fatal(err)
	}
	writeBackupStagingFixture(t, interrupted)
	if err := backupSQLite(t.Context(), sourcePath, directory); err == nil {
		t.Fatal("a second worker backed up over a live worker")
	}
	if _, err := os.Stat(filepath.Join(interrupted, "coord.sqlite")); err != nil {
		t.Fatalf("a second worker removed the live worker's staging file: %v", err)
	}
	if err := active.Close(); err != nil {
		t.Fatal(err)
	}

	parent, err := os.Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	staging, probeErr := openBackupEntry(parent, filepath.Base(interrupted), syscall.O_RDONLY|syscall.O_DIRECTORY)
	_ = parent.Close()
	if probeErr == nil {
		_ = staging.Close()
	} else if !errors.Is(probeErr, syscall.ENOSYS) && !errors.Is(probeErr, syscall.EINVAL) &&
		!errors.Is(probeErr, syscall.EPERM) && !errors.Is(probeErr, syscall.EACCES) {
		t.Fatalf("inspect staging without crossing mounts: %v", probeErr)
	}

	// An abrupt process exit releases the lock but leaves the staging file.
	if err := backupSQLite(t.Context(), sourcePath, directory); err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(interrupted)
	if probeErr == nil && !os.IsNotExist(statErr) {
		t.Fatalf("expected interrupted staging to be removed: %v", statErr)
	}
	if probeErr != nil && statErr != nil {
		t.Fatalf("expected interrupted staging to be kept without openat2: %v", statErr)
	}
	if _, err := os.Stat(snapshots[0]); err != nil {
		t.Fatalf("previous verified snapshot was removed: %v", err)
	}
	newSnapshots, err := filepath.Glob(filepath.Join(directory, "coord-*", "coord.sqlite.sha256"))
	if err != nil || len(newSnapshots) != 2 {
		t.Fatalf("expected the old snapshot and a new one, got %v (%v)", newSnapshots, err)
	}
}

func TestSQLiteBackupPreservesSourceDirectoryDuringCleanup(t *testing.T) {
	for _, name := range []string{".coord-live", ".coord-20300102T150405.001122334Z-42"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, "backups")
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(root, "alias")
			if err := os.Symlink(directory, alias); err != nil {
				t.Fatal(err)
			}
			live := filepath.Join(alias, name, "data")
			if err := os.MkdirAll(live, 0700); err != nil {
				t.Fatal(err)
			}
			sourcePath := filepath.Join(live, "coord.sqlite")
			source, release, err := openDatabase(sourcePath, true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(release)
			if err := migrate(t.Context(), source); err != nil {
				t.Fatal(err)
			}
			unrelated := filepath.Join(directory, ".coord-20300102T150405.001122334Z-settings")
			if err := os.Mkdir(unrelated, 0700); err != nil {
				t.Fatal(err)
			}

			backupErr := backupSQLite(t.Context(), sourcePath, directory)
			if _, err := os.Stat(sourcePath); err != nil {
				t.Fatalf("backup removed the live database: %v (backup error: %v)", err, backupErr)
			}
			if _, err := os.Stat(unrelated); err != nil {
				t.Fatalf("backup removed an unrelated directory: %v", err)
			}
			if backupErr != nil {
				t.Fatalf("backup of the live database failed: %v", backupErr)
			}
		})
	}
}

func writeBackupStagingFixture(t *testing.T, directory string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, ".coord-staging"), []byte("coord SQLite staging v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteBackupPreservesUnverifiedPreparations(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "live.sqlite")
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	source, release, err := openDatabase(path, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if err := migrate(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if err := backupSQLite(t.Context(), path, root); err != nil {
		t.Fatal(err)
	}
	snapshots, err := filepath.Glob(filepath.Join(root, "coord-*", "coord.sqlite.sha256"))
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("want a previous verified snapshot, got %v (%v)", snapshots, err)
	}
	invalidPrefix := ".coord-20300102T150405.001122334Z-"
	var keep []string
	for index, scenario := range []struct {
		attested bool
		files    func(dir string) []string
	}{
		{attested: false, files: func(dir string) []string {
			path := filepath.Join(dir, "coord.sqlite")
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			return []string{path}
		}},
		{attested: true, files: func(dir string) []string {
			dir = filepath.Join(dir, "nested")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "coord.sqlite")
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			return []string{path}
		}},
		{attested: true, files: func(dir string) []string {
			names := []string{"coord.sqlite", "coord.sqlite-wal", "coord.sqlite-shm"}
			var aliases []string
			for index, suffix := range []string{"", "-wal", "-shm"} {
				alias := filepath.Join(dir, names[index])
				if err := os.Link(path+suffix, alias); err != nil {
					t.Fatal(err)
				}
				aliases = append(aliases, alias)
			}
			return aliases
		}},
		{attested: true, files: func(dir string) []string {
			alias := filepath.Join(dir, "coord.sqlite")
			if err := os.Symlink(path, alias); err != nil {
				t.Fatal(err)
			}
			return []string{alias}
		}},
	} {
		dir := filepath.Join(root, invalidPrefix+fmt.Sprint(index))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if scenario.attested {
			writeBackupStagingFixture(t, dir)
		}
		keep = append(keep, scenario.files(dir)...)
	}
	if err := backupSQLite(t.Context(), path, root); err != nil {
		t.Fatal(err)
	}
	for _, path := range append(keep, snapshots[0]) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("backup removed an unrelated file %q: %v", filepath.Base(path), err)
		}
	}
}

func TestSQLiteBackupPreservesBindMountedSource(t *testing.T) {
	const rootEnv = "COORD_TEST_BACKUP_BIND_ROOT"
	if root := os.Getenv(rootEnv); root != "" {
		sourcePath := filepath.Join(root, "live", "coord.sqlite")
		backupErr := backupSQLite(t.Context(), sourcePath, filepath.Join(root, "backups"))
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if _, err := os.Stat(sourcePath + suffix); err != nil {
				t.Errorf("backup removed the bind-mounted source or sidecar %q: %v", suffix, err)
			}
		}
		snapshots, err := filepath.Glob(filepath.Join(root, "backups", "coord-*", "coord.sqlite.sha256"))
		if backupErr != nil || err != nil || len(snapshots) != 2 {
			t.Fatalf("want previous and new verified snapshots: %v (%v, %v)", snapshots, backupErr, err)
		}
		return
	}
	if os.Getenv("COORD_TEST_BIND_MOUNT") != "1" {
		t.Skip("set COORD_TEST_BIND_MOUNT=1 to run the Linux bind-mount regression")
	}
	if err := exec.CommandContext(t.Context(), "unshare", "-Ur", "-m", "true").Run(); err != nil {
		t.Skipf("could not create isolated mount namespace: %v", err)
	}
	root := t.TempDir()
	backupDir := filepath.Join(root, "backups")
	sourceDir := filepath.Join(root, "live")
	mountDir := filepath.Join(backupDir, ".coord-20300102T150405.001122334Z-42")
	fileMountDir := filepath.Join(backupDir, ".coord-20300102T150405.001122334Z-43")
	for _, dir := range []string{backupDir, sourceDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	sourcePath := filepath.Join(sourceDir, "coord.sqlite")
	source, release, err := openDatabase(sourcePath, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if err := migrate(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if err := backupSQLite(t.Context(), sourcePath, backupDir); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{mountDir, fileMountDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeBackupStagingFixture(t, sourceDir)
	writeBackupStagingFixture(t, fileMountDir)
	fileMount := filepath.Join(fileMountDir, "coord.sqlite-shm")
	if err := os.WriteFile(fileMount, nil, 0600); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", "-Ur", "-m", "--", "sh", "-ec",
		`mount --bind "$1" "$2"; mount --bind "$3" "$4"; exec "$5" -test.run '^TestSQLiteBackupPreservesBindMountedSource$'`,
		"coord-backup-test", sourceDir, mountDir, sourcePath+"-shm", fileMount, binary)
	cmd.Env = append(os.Environ(), rootEnv+"="+root)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bind-mount regression: %v\n%s", err, output)
	}
}
