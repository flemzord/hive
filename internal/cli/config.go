package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flemzord/hive/internal/client"
)

var errMissingSession = errors.New("agent session missing: set --session or HIVE_SESSION")

// IdentityOptions carries explicitly supplied flags. Environment defaults are resolved separately.
type IdentityOptions struct {
	Session string
	Tool    string
	Name    string
	DevUser string
	Human   bool
}

// ResolveIdentity uses stable tool session IDs without reusing an identity across unrelated sessions.
func ResolveIdentity(flags IdentityOptions, getenv func(string) string) (IdentityOptions, error) {
	flags.DevUser = firstValue(flags.DevUser, getenv("HIVE_DEV_USER"))
	if flags.Human {
		if flags.Session != "" || flags.Tool != "" || flags.Name != "" {
			return IdentityOptions{}, errors.New("--human cannot be used with --session, --tool or --name")
		}
		return flags, nil
	}
	detectedSession, detectedTool := detectTool(getenv)
	flags.Session = firstValue(flags.Session, getenv("HIVE_SESSION"), detectedSession)
	if flags.Session == "" {
		return IdentityOptions{}, errMissingSession
	}
	if len(flags.Session) > 512 || !utf8.ValidString(flags.Session) || strings.ContainsFunc(flags.Session, unicode.IsControl) {
		return IdentityOptions{}, errors.New("invalid agent session: use at most 512 bytes of UTF-8 without control characters")
	}
	flags.Tool = firstValue(flags.Tool, getenv("HIVE_TOOL"), detectedTool)
	flags.Name = firstValue(flags.Name, getenv("HIVE_NAME"))
	return flags, nil
}

func detectTool(getenv func(string) string) (session, tool string) {
	// A T3 thread can outlive a provider session and switch providers.
	if thread := strings.TrimSpace(getenv("T3CODE_THREAD_ID")); thread != "" {
		return "t3:" + thread, "t3code"
	}
	for _, source := range []struct{ env, tool string }{
		{"CODEX_THREAD_ID", "codex"},
		{"CLAUDE_CODE_SESSION_ID", "claude-code"},
		{"CLAUDE_SESSION_ID", "claude-code"},
		{"PI_SESSION_ID", "pi"},
	} {
		if session := strings.TrimSpace(getenv(source.env)); session != "" {
			return session, source.tool
		}
	}
	return "", ""
}

func firstValue(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

type serverConfig struct {
	URL string `json:"server_url"`
}

// LoadServerURL reads the only persistent client setting. No identity or credential is stored.
func LoadServerURL(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read Hive configuration: %w", err)
	}
	var cfg serverConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", errors.New("invalid Hive configuration: run hive connect again")
	}
	return client.NormalizeServerURL(cfg.URL)
}

// SaveServerURL replaces the configuration only after the new file is complete.
func SaveServerURL(dir, serverURL string) error {
	serverURL, err := client.NormalizeServerURL(serverURL)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create Hive configuration directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return fmt.Errorf("create Hive configuration: %w", err)
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(serverConfig{URL: serverURL})
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("write Hive configuration: %w", err)
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, "config.json")); err != nil {
		return fmt.Errorf("save Hive configuration: %w", err)
	}
	return nil
}
