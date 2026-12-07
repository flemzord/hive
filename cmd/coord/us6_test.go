package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestTimelineCopyPreservesChronologyAndSafeErrors(t *testing.T) {
	client, env := authorizedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("copy must be a read")
		}
		switch r.URL.Path {
		case "/v1/threads/thread-1/timeline":
			respond(w, `{"through":"32","text":"confirmed thread chronology"}`)
		case "/v1/threads/thread-2/timeline":
			w.WriteHeader(404)
			respond(w, `{"error":{"code":"not_found","request_id":"r-1","private_context":"other team content"}}`)
		}
	})
	exit, reply, _ := invoke(t, client, env, "", "timeline", "copy", "--thread", "thread-1")
	if exit != 0 || reply["through"] != "32" || reply["text"] != "confirmed thread chronology" {
		t.Fatalf("copy altered the server chronology: %#v", reply)
	}
	exit, reply, text := invoke(t, client, env, "", "timeline", "copy", "--thread", "thread-2")
	if exit != 1 || code(reply) != "not_found" || strings.Contains(text, "other team") {
		t.Fatalf("unexpected error: %s", text)
	}
}
