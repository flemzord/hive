package smoke

import (
	"os/exec"
	"testing"
)

func TestVersion(t *testing.T) {
	for _, name := range []string{"hive", "hived"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("go", "run", "-ldflags=-X main.version=1.2.3", "./cmd/"+name, "--version")
			cmd.Dir = "../.."
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != name+" 1.2.3\n" {
				t.Fatalf("version: %q, err: %v", out, err)
			}
		})
	}
}
