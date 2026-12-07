package main

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/formancehq/slack-agent/internal/publish"
)

const tmpfsMagic = 0x01021994

type profile struct {
	Origin      string    `json:"origin"`
	AgentID     string    `json:"agent_id,omitempty"`
	Token       string    `json:"token,omitempty"`
	TokenExpiry time.Time `json:"token_expiry,omitzero"`
	Device      *pending  `json:"device,omitempty"`
}

type profileStore struct {
	root *os.Root
	name string
}

func openProfile(directory, name string) (profileStore, error) {
	name = cmp.Or(name, "default")
	if !publish.ValidID(name) || !filepath.IsAbs(directory) {
		return profileStore{}, errors.New("profile path is invalid")
	}
	base, err := os.OpenRoot(directory)
	if err != nil {
		return profileStore{}, err
	}
	defer base.Close()
	if err := validateRuntime(base); err != nil {
		return profileStore{}, err
	}
	if err := base.Mkdir("coord", 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return profileStore{}, err
	}
	root, err := base.OpenRoot("coord")
	if err != nil {
		return profileStore{}, err
	}
	if err := validateRuntime(root); err != nil {
		_ = root.Close()
		return profileStore{}, err
	}
	return profileStore{root: root, name: name + ".json"}, nil
}

func validateRuntime(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	if err := validateFile(f, 0700, true); err != nil {
		return err
	}
	var storage syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &storage); err != nil {
		return err
	}
	if storage.Type != tmpfsMagic {
		return errors.New("profile requires tmpfs")
	}
	return nil
}

func validateFile(f *os.File, mode fs.FileMode, dir bool) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || fi.Mode().Perm() != mode ||
		(dir && !fi.IsDir()) || (!dir && (!fi.Mode().IsRegular() || st.Nlink != 1)) {
		return errors.New("unsafe profile")
	}
	return nil
}

func (s profileStore) load() (profile, error) {
	var p profile
	f, err := s.root.OpenFile(s.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	defer f.Close()
	if err := validateFile(f, 0600, false); err != nil {
		return p, err
	}
	data, err := io.ReadAll(io.LimitReader(f, requestLimit+1))
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	return p, err
}

func (s profileStore) save(p profile) error {
	temp := ".new-" + rand.Text()
	f, err := s.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer s.root.Remove(temp)
	if err := errors.Join(json.NewEncoder(f).Encode(p), f.Close()); err != nil {
		return err
	}
	return s.root.Rename(temp, s.name)
}

func (s profileStore) lock() (func(), error) {
	f, err := s.root.OpenFile(s.name+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err := validateFile(f, 0600, false); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("profile is in use: %w", err)
	}
	return func() { _ = f.Close() }, nil
}

func (s profileStore) close() { _ = s.root.Close() }
