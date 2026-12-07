package main

import (
	"strings"
	"testing"
)

func TestConfigRequiresHTTPSPublicURL(t *testing.T) {
	base := `database_path = "/var/lib/coord/coord.sqlite"
backup_directory = "/var/lib/coord-backups"
oidc_issuer = "https://issuer.example"
oidc_client_id = "coord-recipe"
`
	if _, err := decodeConfig(strings.NewReader(base + "public_url = \"http://coord.example\"\n")); err == nil {
		t.Fatal("insecure public URL should be rejected")
	}
	cfg, err := decodeConfig(strings.NewReader(base + "public_url = \"https://coord.example\"\n"))
	if err != nil || cfg.ListenAddress != "127.0.0.1:8080" {
		t.Fatalf("configuration/default: %v", err)
	}
}

func TestSQLiteConfigRejectsRelativePaths(t *testing.T) {
	base := `
oidc_issuer = "https://issuer.example"
oidc_client_id = "coord-recipe"
public_url = "https://coord.example"
`
	for _, cfg := range []string{
		"database_path = \"coord.sqlite\"\nbackup_directory = \"/backups\"\n",
		"database_path = \"/data/coord.sqlite\"\nbackup_directory = \"backups\"\n",
	} {
		if _, err := decodeConfig(strings.NewReader(base + cfg)); err == nil {
			t.Fatal("relative storage paths should be rejected")
		}
	}
}

func TestBootstrapConfigValidatesSpaceBeforeStartup(t *testing.T) {
	base := `
database_path = "/data/coord.sqlite"
backup_directory = "/backups"
oidc_issuer = "https://issuer.example"
oidc_client_id = "coord-recipe"
public_url = "https://coord.example"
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
