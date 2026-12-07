package publish

import (
	"errors"
	"regexp"
	"unicode"
	"unicode/utf8"
)

var (
	ErrSecret  = errors.New("secret_detected")
	ErrInvalid = errors.New("invalid_input")
)

var sensitive = regexp.MustCompile(
	`-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----` +
		`|\b(?:AKIA|ASIA)[A-Z0-9]{16}\b` +
		`|\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|xox[baprs]-[A-Za-z0-9-]{12,})` +
		`|(?i:\bauthorization[ \t]*:[ \t]*(?:bearer|basic)[ \t]+[A-Za-z0-9_./+~=-]{12,})` +
		`|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`,
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// ValidID checks the identifier format supported by terminal clients.
func ValidID(value string) bool { return identifier.MatchString(value) }

func Check(fields ...string) error {
	for _, field := range fields {
		if len(field) > 16<<10 || !utf8.ValidString(field) {
			return ErrInvalid
		}
		for _, char := range field {
			if unicode.IsControl(char) && char != '\n' && char != '\r' && char != '\t' {
				return ErrInvalid
			}
		}
		if sensitive.MatchString(field) {
			return ErrSecret
		}
	}
	return nil
}
