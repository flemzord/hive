package main

import (
	"strings"
	"testing"
)

func TestConfigRequiresHTTPSPublicURL(t *testing.T) {
	base := `database_url = "postgres://localhost:5432/fixture"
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
