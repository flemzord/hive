package main

import (
	"cmp"
	"errors"
	"time"

	"github.com/formancehq/slack-agent/internal/publish"
)

type profile struct {
	Origin      string    `json:"origin"`
	AgentID     string    `json:"agent_id,omitempty"`
	Token       string    `json:"token,omitempty"`
	TokenExpiry time.Time `json:"token_expiry,omitzero"`
	Device      *pending  `json:"device,omitempty"`
}

type profileStore interface {
	load() (profile, error)
	save(profile) error
	lock() (func(), error)
	close()
}

type profileOpener func(directory, name string) (profileStore, error)

func validatedProfileName(name string) (string, error) {
	name = cmp.Or(name, "default")
	if !publish.ValidID(name) {
		return "", errors.New("profile name is invalid")
	}
	return name, nil
}
