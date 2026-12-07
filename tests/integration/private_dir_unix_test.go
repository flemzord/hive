//go:build integration && !windows

package integration

import (
	"os"
	"testing"
)

func makePrivateDir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
}
