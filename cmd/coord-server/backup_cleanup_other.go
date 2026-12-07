//go:build darwin || windows

package main

import (
	"context"
	"os"
)

func prepareBackupCleanup(_ context.Context, _ *os.File, _ string) (func(string) error, error) {
	// Without Linux's mount-aware traversal, leave preparations for an operator.
	return func(string) error { return nil }, nil
}
