package publish_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/formancehq/slack-agent/internal/publish"
)

func TestPublicationRejectsSensitiveValues(t *testing.T) {
	for _, field := range []string{
		"-----BEGIN OPENSSH PRIVATE KEY-----",
		"Authorization: Bearer synthetic-fixture-value-just-for-test",
		"ghp_" + strings.Repeat("Z", 36),
		"AKIA" + strings.Repeat("Z", 16),
	} {
		if err := publish.Check("Un résultat", field); !errors.Is(err, publish.ErrSecret) {
			t.Errorf("secret fixture should be refused, got %v", err)
		}
	}
}

func TestPublicationValidatesText(t *testing.T) {
	for _, field := range []string{strings.Repeat("x", 16385), "invalide\x00", "\xff"} {
		if err := publish.Check(field); !errors.Is(err, publish.ErrInvalid) {
			t.Errorf("invalid input should be refused, got %v", err)
		}
	}
	if err := publish.Check("Hypothèse\nLe délai a augmenté."); err != nil {
		t.Fatal(err)
	}
}
