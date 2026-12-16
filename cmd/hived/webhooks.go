package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/flemzord/hive/internal/githubhook"
	"github.com/flemzord/hive/internal/server"
	"go.yaml.in/yaml/v3"
)

type webhookConfig struct {
	secret []byte
	routes []githubhook.Route
}

// Validate everything before starting the node or advertising a public listener.
func loadWebhooks(path string) (*webhookConfig, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var cfg struct {
		Webhooks struct {
			Enabled   bool   `yaml:"enabled"`
			Transport string `yaml:"transport"`
			Port      int    `yaml:"port"`
		} `yaml:"webhooks"`
		Integrations struct {
			GitHub struct {
				SecretEnv string             `yaml:"secret_env"`
				Routes    []githubhook.Route `yaml:"routes"`
			} `yaml:"github"`
		} `yaml:"integrations"`
	}
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("invalid webhook configuration: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("expected a single webhook configuration document")
	}
	if !cfg.Webhooks.Enabled {
		return nil, errors.New("remove --webhooks to disable the listener or set webhooks.enabled to true")
	}
	if cfg.Webhooks.Transport != "tailscale-funnel" || cfg.Webhooks.Port != 8443 {
		return nil, errors.New("webhooks require transport tailscale-funnel and port 8443")
	}
	gh := cfg.Integrations.GitHub
	if err := githubhook.ValidateRoutes(gh.Routes); err != nil {
		return nil, fmt.Errorf("invalid GitHub routes: %w", err)
	}
	secret := os.Getenv(gh.SecretEnv)
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("integrations.github.secret_env must name a nonempty environment variable")
	}
	return &webhookConfig{secret: []byte(secret), routes: gh.Routes}, nil
}

func (cfg *webhookConfig) handler(app *server.Server) http.Handler {
	return githubhook.New(cfg.secret, cfg.routes, app.PublishGitHub)
}
