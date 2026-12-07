//go:build integration

package integration

import (
	"bytes"
	"os"
	"testing"
)

func requestProcessBackup(t *testing.T, f *serverProcessFixture, _ *os.Process) {
	t.Helper()
	cmd := f.command("backup")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cmd.Wait(); err != nil {
			t.Errorf("backup command failed: %v: %s", err, output.Bytes())
		}
	})
}
