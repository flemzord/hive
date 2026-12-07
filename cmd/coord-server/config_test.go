package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigRequiresHTTPSPublicURL(t *testing.T) {
	base := validStorageConfig(t) + issuerConfig
	if _, err := decodeConfig(strings.NewReader(base + "public_url = \"http://coord.example\"\n")); err == nil {
		t.Fatal("insecure public URL should be rejected")
	}
	cfg, err := decodeConfig(strings.NewReader(base + "public_url = \"https://coord.example\"\n"))
	if err != nil || cfg.ListenAddress != "127.0.0.1:8080" {
		t.Fatalf("configuration/default: %v", err)
	}
}

func TestSQLiteConfigRejectsRelativePaths(t *testing.T) {
	base := issuerConfig + "public_url = \"https://coord.example\"\n"
	dir := t.TempDir()
	for _, cfg := range []string{
		fmt.Sprintf("database_path = \"coord.sqlite\"\nbackup_directory = %q\n", dir),
		fmt.Sprintf("database_path = %q\nbackup_directory = \"backups\"\n", filepath.Join(dir, "coord.sqlite")),
	} {
		if _, err := decodeConfig(strings.NewReader(base + cfg)); err == nil {
			t.Fatal("relative storage paths should be rejected")
		}
	}
}

func TestBootstrapConfigValidatesSpaceBeforeStartup(t *testing.T) {
	base := validStorageConfig(t) + issuerConfig + `public_url = "https://coord.example"
[bootstrap]
subject = "operator-subject"
space_name = "Incidents"
`
	cfg, err := decodeConfig(strings.NewReader(base + "space_id = \"incidents-prod\"\n"))
	if err != nil || cfg.Bootstrap.Subject != "operator-subject" ||
		cfg.Bootstrap.SpaceID != "incidents-prod" || cfg.Bootstrap.SpaceName != "Incidents" {
		t.Fatalf("bootstrap configuration failed to decode: %v", err)
	}
	for _, entry := range []string{
		"",
		"space_id = \"incidents.prod\"\n",
		"space_id = \"ghp_" + strings.Repeat("X", 36) + "\"\n",
	} {
		if _, err := decodeConfig(strings.NewReader(base + entry)); err == nil {
			t.Error("bootstrap configuration must reject missing or unsafe space identifiers")
		}
	}
}

const issuerConfig = `oidc_issuer = "https://issuer.example"
oidc_client_id = "coord-recipe"
`

func validStorageConfig(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("database_path = %q\nbackup_directory = %q\n",
		filepath.Join(t.TempDir(), "coord.sqlite"), t.TempDir())
}
