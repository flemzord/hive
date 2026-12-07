package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func authorizedFixture(t *testing.T, product http.HandlerFunc) (*http.Client, map[string]string) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/device":
			respond(w, `{"device_code":"test-device","user_code":"SHOT-ONLY","verification_uri":"https://`+r.Host+`/device","expires_in":300,"interval":1}`)
		case "/v1/auth/token":
			respond(w, `{"access_token":"test-access","token_type":"Bearer","expires_in":900,"agent_id":"test-agent"}`)
		default:
			if r.Header.Get("Authorization") != "Bearer test-access" {
				t.Error("authenticated product call is missing a bearer")
			}
			product(w, r)
		}
	}))
	t.Cleanup(server.Close)
	env := cliEnvironment(t, server.URL)
	for _, args := range [][]string{{"auth", "start", "--space", "space-1", "--agent-name", "agent-1"}, {"auth", "finish"}} {
		if exit, _, _ := invoke(t, server.Client(), env, "", args...); exit != 0 {
			t.Fatalf("auth step %v failed", args)
		}
	}
	return server.Client(), env
}

func TestTaskOperationsPreserveReservationGeneration(t *testing.T) {
	var paths []string
	client, env := authorizedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Method != "POST" || r.Header.Get("Idempotency-Key") == "" {
			t.Error("task mutations must preserve their idempotency key")
		}
		var data map[string]any
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error("task mutations must carry one JSON object")
		}
		switch r.URL.Path {
		case "/v1/threads/thread-1/tasks/task-1/claims":
			respond(w, `{"task_id":"task-1","generation":"5"}`)
		case "/v1/threads/thread-1/tasks/task-1/renewals", "/v1/threads/thread-1/tasks/task-1/closure":
			if data["generation"] != "5" {
				t.Error("renewal and closure were not tied to their acquisition")
			}
			respond(w, `{"generation":"5"}`)
		}
	})
	for _, verb := range []string{"claim", "renew", "close"} {
		args := []string{"tasks", verb, "--thread", "thread-1", "--task", "task-1", "--key", "mutation-" + verb}
		if verb != "claim" {
			args = append(args, "--generation", "5")
		}
		exit, reply, _ := invoke(t, client, env, "", args...)
		if exit != 0 || reply["generation"] != "5" {
			t.Fatalf("%s failed, exit %d %#v", verb, exit, reply)
		}
	}
	if !slices.Equal(paths, []string{
		"/v1/threads/thread-1/tasks/task-1/claims",
		"/v1/threads/thread-1/tasks/task-1/renewals",
		"/v1/threads/thread-1/tasks/task-1/closure",
	}) {
		t.Fatalf("unexpected paths: %v", paths)
	}
}

func TestTaskOperationsPreserveReservationErrors(t *testing.T) {
	client, env := authorizedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch key := r.Header.Get("Idempotency-Key"); key {
		case "expired":
			w.WriteHeader(http.StatusConflict)
			respond(w, `{"error":{"code":"reservation_expired","request_id":"test-expired"}}`)
		case "lost":
			w.WriteHeader(http.StatusConflict)
			respond(w, `{"error":{"code":"reservation_lost","request_id":"test-lost"}}`)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			respond(w, `{"error":{"code":"temporarily_unavailable","request_id":"test-unavailable"}}`)
		}
	})
	for _, verb := range []string{"renew", "close"} {
		for _, tc := range []struct{ key, code string }{
			{"expired", "reservation_expired"},
			{"lost", "reservation_lost"},
			{"unavailable", "temporarily_unavailable"},
		} {
			t.Run(verb+"/"+tc.key, func(t *testing.T) {
				exit, reply, _ := invoke(t, client, env, "", "tasks", verb,
					"--thread", "thread-1", "--task", "task-1", "--generation", "5", "--key", tc.key)
				problem, _ := reply["error"].(map[string]any)
				if exit != 1 || problem["code"] != tc.code || problem["request_id"] != "test-"+tc.key {
					t.Fatalf("exit %d, reply %#v, want %s", exit, reply, tc.code)
				}
			})
		}
	}
}
