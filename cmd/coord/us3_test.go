package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestWaitAndResumeKeepServerCursors(t *testing.T) {
	client, env := authorizedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/threads/thread-1/reply-waits":
			if r.Method != "POST" {
				t.Error("wait method differs from contract")
			}
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["entry_id"] != "entry-1" ||
				data["recipient_id"] != "other-agent" || data["recipient_kind"] != "agent" {
				t.Error("wait discarded its exact recipient or entry")
			}
			respond(w, `{"status":"deadline"}`)
		case "/v1/threads/thread-1/resume":
			if r.Method != "GET" || r.URL.Query().Get("limit") != "100" || r.URL.Query().Get("wait_seconds") != "60" {
				t.Error("resume did not preserve its options")
			}
			respond(w, `{"ack_through":"23","entries":[{"seq":"24","entry_id":"entry-24"}]}`)
		case "/v1/threads/thread-1/read-position":
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["through"] != "24" || r.Method != "PUT" {
				t.Error("resume acknowledgement does not reflect the confirmed position")
			}
			respond(w, `{"ack_through":"24"}`)
		}
	})
	for _, step := range []struct {
		args         []string
		field, value string
	}{
		{[]string{"reply", "wait", "--thread", "thread-1", "--entry", "entry-1", "--recipient", "other-agent", "--recipient-kind", "agent", "--deadline", time.Now().Add(time.Minute).Format(time.RFC3339)}, "status", "deadline"},
		{[]string{"resume", "read", "--thread", "thread-1", "--limit", "100", "--wait-seconds", "60"}, "ack_through", "23"},
		{[]string{"resume", "ack", "--thread", "thread-1", "--through", "24"}, "ack_through", "24"},
	} {
		if exit, reply, _ := invoke(t, client, env, "", step.args...); exit != 0 || reply[step.field] != step.value {
			t.Fatalf("unexpected result for %q: %#v", step.args, reply)
		}
	}
}
