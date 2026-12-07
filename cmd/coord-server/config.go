package main

import (
	"cmp"
	"errors"
	"io"
	"net/url"
	"path/filepath"

	"github.com/BurntSushi/toml"
	"github.com/formancehq/slack-agent/internal/identity"
)

type config struct {
	ListenAddress   string                  `toml:"listen_address"`
	DatabasePath    string                  `toml:"database_path"`
	BackupDirectory string                  `toml:"backup_directory"`
	OIDCIssuer      string                  `toml:"oidc_issuer"`
	OIDCClientID    string                  `toml:"oidc_client_id"`
	PublicURL       string                  `toml:"public_url"`
	TelemetryURL    string                  `toml:"telemetry_url"`
	MaxWaits        int                     `toml:"max_waits"`
	Bootstrap       identity.BootstrapSpace `toml:"bootstrap"`
}

func decodeConfig(r io.Reader) (config, error) {
	var c config
	meta, err := toml.NewDecoder(io.LimitReader(r, 64<<10)).Decode(&c)
	if err != nil || len(meta.Undecoded()) != 0 {
		return c, errors.New("configuration TOML invalide ou clé inconnue")
	}
	c.ListenAddress = cmp.Or(c.ListenAddress, "127.0.0.1:8080")
	c.MaxWaits = cmp.Or(c.MaxWaits, 64)
	if !filepath.IsAbs(c.DatabasePath) || filepath.Clean(c.DatabasePath) != c.DatabasePath || !localStoragePath(c.DatabasePath) {
		return c, errors.New("database_path doit être un chemin absolu local vers un fichier")
	}
	if !filepath.IsAbs(c.BackupDirectory) || filepath.Clean(c.BackupDirectory) != c.BackupDirectory || !localStoragePath(c.BackupDirectory) {
		return c, errors.New("backup_directory doit être un chemin absolu local vers un répertoire")
	}
	if !httpsURL(c.PublicURL, false) {
		return c, errors.New("public_url doit être une origine HTTPS")
	}
	if !httpsURL(c.OIDCIssuer, true) || c.OIDCClientID == "" {
		return c, errors.New("oidc_issuer HTTPS et oidc_client_id requis")
	}
	if c.TelemetryURL != "" && !httpsURL(c.TelemetryURL, false) {
		return c, errors.New("telemetry_url doit être une origine HTTPS")
	}
	if c.MaxWaits < 1 || c.MaxWaits > 4096 {
		return c, errors.New("max_waits hors limites")
	}
	if err := c.Bootstrap.Validate(); err != nil {
		return c, err
	}
	return c, nil
}

func httpsURL(raw string, allowPath bool) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		(allowPath || u.Path == "")
}
