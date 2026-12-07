package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func cliEnvironment(t *testing.T, address string) map[string]string {
	t.Helper()
	tmp, err := os.MkdirTemp("/dev/shm", "coord-cli-test-")
	if err != nil {
		t.Skip("Linux tmpfs fixture unavailable")
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	return map[string]string{"XDG_RUNTIME_DIR": tmp, "COORD_URL": address, "COORD_PROFILE": "independent-test"}
}

func TestApprovedProfilePublishesAndNeverEmitsCredentials(t *testing.T) {
	const confidential = "synthetic-confidential-device"
	const token = "synthetic-short-token"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/device":
			if r.Method != "POST" || r.FormValue("client_id") != "coord" || r.FormValue("space_id") != "space-one" {
				t.Error("device request does not match RFC and expected space")
			}
			respond(w, `{"device_code":"`+confidential+`","user_code":"ABCD-1234","verification_uri":"https://`+r.Host+`/device","expires_in":300,"interval":1}`)
		case "/v1/auth/token":
			if r.Method != "POST" || r.FormValue("device_code") != confidential ||
				r.FormValue("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
				t.Error("unexpected exchange request")
			}
			respond(w, `{"access_token":"`+token+`","token_type":"Bearer","expires_in":900,"agent_id":"agent-1"}`)
		case "/v1/threads/thread-one/entries":
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+token ||
				r.Header.Get("Idempotency-Key") != "publish-1" {
				t.Error("unexpected publish request")
			}
			respond(w, `{"entry_id":"entry-immutable"}`)
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := cliEnvironment(t, srv.URL)
	for _, step := range []struct {
		input string
		args  []string
		field string
		value string
	}{
		{"", []string{"auth", "start", "--space", "space-one", "--agent-name", "agent"}, "user_code", "ABCD-1234"},
		{"", []string{"auth", "finish"}, "agent_id", "agent-1"},
		{`{"kind":"hypothesis","body":"Test data"}`, []string{"entries", "post", "--thread", "thread-one", "--key", "publish-1"}, "entry_id", "entry-immutable"},
	} {
		exit, reply, out := invoke(t, srv.Client(), env, step.input, step.args...)
		if exit != 0 || reply[step.field] != step.value || strings.Contains(out, confidential) || strings.Contains(out, token) {
			t.Fatalf("command %v, exit %d, stdout %q", step.args, exit, out)
		}
	}
}

func TestApprovalInstructionsRejectConfidentialValuesInURL(t *testing.T) {
	const confidential = "synthetic-confidential-device"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/auth/device" {
			t.Errorf("unexpected auth route %s", r.URL.Path)
		}
		respond(w, `{"device_code":"`+confidential+`","user_code":"ABCD-1234","verification_uri":"https://`+
			r.Host+`/device?device_code=`+confidential+`","expires_in":300,"interval":1}`)
	}))
	defer srv.Close()
	env := cliEnvironment(t, srv.URL)
	exit, reply, out := invoke(t, srv.Client(), env, "", "auth", "start", "--space", "space-one", "--agent-name", "agent")
	if exit != 1 || code(reply) != "temporarily_unavailable" || strings.Contains(out, confidential) {
		t.Fatal("terminal exposed an unsafe verification URL")
	}
}

func TestPrivateRuntimeIsRequiredBeforePairing(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unsafe runtime must fail before initiating an external call")
		w.WriteHeader(500)
	}))
	defer srv.Close()
	env := cliEnvironment(t, srv.URL)
	if err := os.Chmod(env["XDG_RUNTIME_DIR"], 0755); err != nil {
		t.Fatal(err)
	}
	exit, reply, _ := invoke(t, srv.Client(), env, "", "auth", "start", "--space", "space-one", "--agent-name", "agent")
	if exit != 1 || code(reply) != "secure_runtime_required" {
		t.Fatalf("unexpected result: exit %d %#v", exit, reply)
	}
}

func TestDifferentOriginDoesNotUseExistingToken(t *testing.T) {
	client, env := authorizedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("origin check should happen before any product call")
		w.WriteHeader(500)
	})
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("product call to a different origin should not take place")
		w.WriteHeader(500)
	}))
	defer other.Close()
	env["COORD_URL"] = other.URL
	exit, reply, _ := invoke(t, client, env, "", "spaces", "list")
	if exit != 1 || code(reply) != "authentication_required" {
		t.Fatalf("unexpected result: exit %d %#v", exit, reply)
	}
}
