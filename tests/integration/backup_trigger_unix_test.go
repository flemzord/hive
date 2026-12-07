//go:build integration && !windows

package integration

import (
	"os"
	"syscall"
	"testing"
)

func requestProcessBackup(t *testing.T, _ *serverProcessFixture, process *os.Process) {
	t.Helper()
	if err := process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
}
