package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func cliEnvironment(t *testing.T, address string) testCLIEnv {
	t.Helper()
	tmp, err := os.MkdirTemp("/dev/shm", "coord-cli-test-")
	if err != nil {
		t.Skip("Linux tmpfs fixture unavailable")
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	return testCLIEnv{values: map[string]string{"XDG_RUNTIME_DIR": tmp, "COORD_URL": address, "COORD_PROFILE": "independent-test"}}
}

func TestPrivateRuntimeIsRequiredBeforePairing(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unsafe runtime must fail before initiating an external call")
		w.WriteHeader(500)
	}))
	defer srv.Close()
	env := cliEnvironment(t, srv.URL)
	if err := os.Chmod(env.values["XDG_RUNTIME_DIR"], 0755); err != nil {
		t.Fatal(err)
	}
	exit, reply, _ := invoke(t, srv.Client(), env, "", "auth", "start", "--space", "space-one", "--agent-name", "agent")
	if exit != 1 || code(reply) != "secure_runtime_required" {
		t.Fatalf("unexpected result: exit %d %#v", exit, reply)
	}
}
