package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestQueueCodexSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX stub")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("OUT", filepath.Join(dir, "args"))
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$OUT\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const thread = "01a27610-e1d9-7ec3-818f-fd04c340b657"
	const ch = "c:63cf330dc785298f4cdf80eb"
	for _, input := range [][2]string{{"not-a-thread", ch}, {thread, ch + " text"}, {thread, ""}} {
		if err := queueCodex(t.Context(), input[0], input[1], "mention", []uint64{1}); err == nil {
			t.Fatal("accepted invalid IDs")
		}
	}
	if err := queueCodex(t.Context(), thread, ch, "mention", []uint64{12, 13}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(os.Getenv("OUT"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(args) != 5 || strings.Join(args[:4], " ") != "queue --thread "+thread+" --message" || !strings.Contains(args[4], "[12 13] in channel "+ch) {
		t.Fatalf("unexpected queue invocation %q", args)
	}

	if err := queueCodex(t.Context(), thread, ch, "label_match", []uint64{0}); err == nil {
		t.Fatal("accepted invalid message ID")
	}
	if err := queueCodex(t.Context(), thread, ch, "label_match", []uint64{812, 815}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(os.Getenv("OUT"))
	if err != nil {
		t.Fatal(err)
	}
	args = strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(args) != 10 || !strings.Contains(args[9], "[812 815] in channel "+ch) || !strings.Contains(args[9], "hive_read") || strings.Contains(args[9], "hive_inbox") || strings.Contains(args[9], "hive_ack") {
		t.Fatalf("unexpected label signal %q", args)
	}
}
