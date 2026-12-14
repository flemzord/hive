package cli_test

import (
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/cli"
)

func TestResolveIdentityPreservesDistinctToolSessions(t *testing.T) {
	env := map[string]string{"CODEX_THREAD_ID": "thread-1"}
	getenv := func(key string) string { return env[key] }
	first, err := cli.ResolveIdentity(cli.IdentityOptions{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	env["CODEX_THREAD_ID"] = "thread-2"
	second, err := cli.ResolveIdentity(cli.IdentityOptions{Name: "Pair"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if first.Session != "thread-1" || first.Tool != "codex" || first.Name != "" || second.Session != "thread-2" || second.Tool != "codex" || second.Name != "Pair" {
		t.Fatalf("expected two distinct tool sessions, got %#v and %#v", first, second)
	}
}

func TestResolveIdentityPrefersT3ThreadAcrossProviders(t *testing.T) {
	for _, provider := range []string{"CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_SESSION_ID", "PI_SESSION_ID"} {
		t.Run(provider, func(t *testing.T) {
			env := map[string]string{"T3CODE_THREAD_ID": "  review-1\n", provider: "provider-session"}
			getenv := func(key string) string { return env[key] }
			got, err := cli.ResolveIdentity(cli.IdentityOptions{}, getenv)
			if err != nil || got.Session != "t3:review-1" || got.Tool != "t3code" || got.Human {
				t.Fatalf("expected the T3 thread identity, got %+v and %v", got, err)
			}
			env["T3CODE_THREAD_ID"] = "   "
			got, err = cli.ResolveIdentity(cli.IdentityOptions{}, getenv)
			if err != nil || got.Session != "provider-session" {
				t.Fatalf("expected the provider session for an empty thread ID, got %+v and %v", got, err)
			}
		})
	}
}

func TestResolveIdentityRejectsInvalidT3Thread(t *testing.T) {
	env := map[string]string{"CODEX_THREAD_ID": "provider-session"}
	getenv := func(key string) string { return env[key] }
	for _, id := range []string{"review\n1", "review\xff", strings.Repeat("x", 510)} {
		env["T3CODE_THREAD_ID"] = id
		if _, err := cli.ResolveIdentity(cli.IdentityOptions{}, getenv); err == nil {
			t.Fatal("an invalid T3 thread must not silently switch to another identity")
		}
	}
	if got, err := cli.ResolveIdentity(cli.IdentityOptions{Session: "override"}, getenv); err != nil || got.Session != "override" {
		t.Fatalf("an explicit session should override the invalid thread ID, got %+v and %v", got, err)
	}
}

func TestResolveIdentityDoesNotShareAnImplicitSession(t *testing.T) {
	getenv := func(string) string { return " " }
	_, err := cli.ResolveIdentity(cli.IdentityOptions{}, getenv)
	if err == nil || !strings.Contains(err.Error(), "--session") {
		t.Fatalf("expected an error that asks for --session, got %v", err)
	}
	identity, err := cli.ResolveIdentity(cli.IdentityOptions{Human: true}, getenv)
	if err != nil || !identity.Human || identity.Session != "" {
		t.Fatalf("expected a human identity without a session, got %#v and %v", identity, err)
	}
}

func TestResolveIdentityPrefersFlagsThenHiveEnvironment(t *testing.T) {
	env := map[string]string{"HIVE_SESSION": "explicit-env", "T3CODE_THREAD_ID": "thread-1", "HIVE_TOOL": "custom-tool", "HIVE_NAME": "Env Name", "HIVE_DEV_USER": "alice"}
	getenv := func(key string) string { return env[key] }
	identity, err := cli.ResolveIdentity(cli.IdentityOptions{Session: "explicit-flag", DevUser: "bob"}, getenv)
	if err != nil || identity.Session != "explicit-flag" || identity.Tool != "custom-tool" || identity.Name != "Env Name" || identity.DevUser != "bob" {
		t.Fatalf("expected explicit flags to override environment values, got %#v and %v", identity, err)
	}
	identity, err = cli.ResolveIdentity(cli.IdentityOptions{}, getenv)
	if err != nil || identity.Session != "explicit-env" || identity.DevUser != "alice" {
		t.Fatalf("expected the identity from the environment, got %#v and %v", identity, err)
	}
}

func TestServerConfigPreservesSafeURLAndRejectsCredentialURLs(t *testing.T) {
	dir := t.TempDir()
	url := "https://hive.example:443"
	if err := cli.SaveServerURL(dir, url+"/"); err != nil {
		t.Fatal(err)
	}
	if err := cli.SaveServerURL(dir, "https://alice:secret@hive.example"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected a URL with credentials to be rejected without exposing the password")
	}
	got, err := cli.LoadServerURL(dir)
	if err != nil || got != url {
		t.Fatalf("expected the saved URL %q, got %q and %v", url, got, err)
	}
}
