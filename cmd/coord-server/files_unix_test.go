//go:build linux || darwin

package main

import (
	"os"
	"testing"
)

func privateTestDirectory(t *testing.T, path string) string {
	t.Helper()
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
