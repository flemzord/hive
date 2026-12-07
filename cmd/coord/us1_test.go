package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestThreadDiscoveryAndFollowingPreserveHTTPContract(t *testing.T) {
	client, env := authorizedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/spaces":
			if r.Method != "GET" || r.URL.Query().Get("limit") != "8" {
				t.Error("space list did not honor limit")
			}
			respond(w, `{"data":[{"space_id":"space-1"}]}`)
		case "/v1/spaces/space-1/threads":
			if r.Method == "POST" {
				var data map[string]any
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil ||
					data["title"] != "Synthetic investigation" || r.Header.Get("Idempotency-Key") != "open-once" {
					t.Error("thread creation lost title or idempotency key")
				}
				respond(w, `{"thread_id":"thread-1"}`)
				return
			}
			if r.Method != "GET" || r.URL.Query().Get("cursor") != "page.cursor" {
				t.Error("thread list did not preserve its opaque cursor")
			}
			respond(w, `{"data":[{"thread_id":"thread-1"}]}`)
		case "/v1/threads/thread-1":
			if r.Method != "GET" {
				t.Error("show thread used unexpected method")
			}
			respond(w, `{"thread_id":"thread-1"}`)
		case "/v1/threads/thread-1/entries":
			if r.Method != "GET" || r.URL.Query().Get("after") != "20" {
				t.Error("read history did not preserve after")
			}
			respond(w, `{"entries":[{"seq":"21","entry_id":"entry-21"}]}`)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
		}
	})
	for _, step := range []struct {
		args  []string
		field string
	}{
		{[]string{"spaces", "list", "--limit", "8"}, "data"},
		{[]string{"threads", "list", "--space", "space-1", "--cursor", "page.cursor"}, "data"},
		{[]string{"threads", "create", "--space", "space-1", "--title", "Synthetic investigation", "--key", "open-once"}, "thread_id"},
		{[]string{"threads", "get", "--thread", "thread-1"}, "thread_id"},
		{[]string{"entries", "list", "--thread", "thread-1", "--after", "20"}, "entries"},
	} {
		if exit, reply, _ := invoke(t, client, env, "", step.args...); exit != 0 || reply[step.field] == nil {
			t.Fatalf("unexpected result for %q: %#v", step.args, reply)
		}
	}
}
