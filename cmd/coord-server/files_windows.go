package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func localFixedVolume(path string) bool {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return false // No UNC, device namespace or mapped network paths.
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func localStoragePath(path string) bool {
	volume := filepath.VolumeName(path)
	return filepath.IsAbs(path) && localFixedVolume(path) && path != volume+`\` &&
		!strings.Contains(path[len(volume):], ":") // No NTFS alternate data streams.
}

func openPrivateDirectory(path string) (*os.File, error) {
	return openPrivateWindowsFile(path, true, false)
}

func validatePrivateFile(path string) error {
	file, err := openPrivateWindowsFile(path, false, false)
	if err != nil {
		return err
	}
	return file.Close()
}

func lockDatabaseDirectory(dir *os.File) (func(), error) {
	// Windows cannot byte-lock the directory itself. A shared lock file keeps the
	// same directory-wide exclusion; closing the handle releases it on exit.
	lock, err := openBackupLock(filepath.Join(dir.Name(), ".coord.lock"))
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}

func openBackupLock(path string) (*os.File, error) {
	file, err := openPrivateWindowsFile(path, false, true)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped)); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func openPrivateWindowsFile(path string, directory, createLock bool) (*os.File, error) {
	if !localStoragePath(path) {
		return nil, errors.New("volume Windows local requis")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access, disposition := uint32(windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES), uint32(windows.OPEN_EXISTING)
	if createLock {
		access |= windows.GENERIC_READ | windows.GENERIC_WRITE
		disposition = windows.OPEN_ALWAYS
	}
	handle, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, disposition, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	if err := checkPrivateWindowsHandle(handle, directory); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func checkPrivateWindowsHandle(handle windows.Handle, directory bool) error {
	var info windows.ByHandleFileInformation
	kind, err := windows.GetFileType(handle)
	if err != nil || kind != windows.FILE_TYPE_DISK {
		return errors.New("fichier sur disque requis")
	}
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory ||
		(!directory && info.NumberOfLinks != 1) {
		return errors.New("lien ou type de fichier Windows inattendu")
	}
	// Check the resolved volume again: an ancestor can be a junction.
	final := make([]uint16, 260)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &final[0], uint32(len(final)), 0)
		if err != nil {
			return err
		}
		if n < uint32(len(final)) {
			resolved := strings.TrimPrefix(windows.UTF16ToString(final[:n]), `\\?\`)
			if !localStoragePath(resolved) {
				return errors.New("volume Windows local requis")
			}
			break
		}
		final = make([]uint16, n+1)
	}
	return checkPrivateWindowsACL(handle, directory)
}

func checkPrivateWindowsACL(handle windows.Handle, directory bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	isTrusted := func(sid *windows.SID) bool {
		return sid != nil && (sid.Equals(user.User.Sid) ||
			sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid))
	}

	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || !isTrusted(owner) {
		return errors.New("propriétaire Windows non autorisé")
	}
	control, _, err := sd.Control()
	if err != nil || (directory && control&windows.SE_DACL_PROTECTED == 0) {
		return errors.New("ACL Windows protégée requise pour le répertoire")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount == 0 {
		return errors.New("ACL Windows privée requise")
	}
	var inheritable bool
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !isTrusted(sid) {
				return errors.New("ACL Windows trop permissive")
			}
			const propagated = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
			if ace.Header.AceFlags&(propagated|windows.NO_PROPAGATE_INHERIT_ACE) == propagated {
				inheritable = true
			}
		default:
			return errors.New("entrée ACL Windows non reconnue")
		}
	}
	if directory && !inheritable {
		return errors.New("ACL Windows privée et héritable requise")
	}
	return nil
}

// Windows flushes file contents, not directory handles. Publish the entire
// same-volume directory with a write-through rename after flushing its files.
func syncBackupDirectory(string) error { return nil }

func publishBackup(_ *os.File, staging, published string) error {
	from, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(published)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return errors.New("publication de la sauvegarde impossible")
	}
	return nil
}

// Windows operators use the separate backup command instead of SIGUSR1.
func notifyBackupSignal(chan os.Signal) func() { return func() {} }
