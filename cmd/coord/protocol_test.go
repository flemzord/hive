package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type testCLIEnv struct {
	values map[string]string
	open   profileOpener
}

func invoke(t *testing.T, client *http.Client, env testCLIEnv, input string, args ...string) (int, map[string]any, string) {
	t.Helper()
	var out bytes.Buffer
	open := env.open
	if open == nil {
		open = openProfile
	}
	exit := run(t.Context(), args, strings.NewReader(input), &out, func(name string) string { return env.values[name] }, client, open)
	var reply map[string]any
	body := out.String()
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatalf("stdout must contain exactly one JSON object: %q, %v", body, err)
	}
	return exit, reply, body
}

func code(reply map[string]any) string {
	failure, _ := reply["error"].(map[string]any)
	value, _ := failure["code"].(string)
	return value
}

func TestInvalidCommandReportsOneSafeJSONError(t *testing.T) {
	exit, reply, body := invoke(t, http.DefaultClient, testCLIEnv{}, "", "entries", "post", "--unknown", "omitted-value")
	if exit != 1 || code(reply) != "invalid_input" || strings.Contains(body, "omitted-value") {
		t.Fatalf("exit %d, stdout %q", exit, body)
	}
}

func TestPlainHTTPIsRejected(t *testing.T) {
	exit, reply, _ := invoke(t, http.DefaultClient, testCLIEnv{values: map[string]string{"COORD_URL": "http://example.test"}}, "", "spaces", "list")
	if exit != 1 || code(reply) != "invalid_input" {
		t.Fatalf("unexpected result: exit %d %#v", exit, reply)
	}
}

func TestPostRequiresJSONFromStdin(t *testing.T) {
	reader := strings.NewReader("unparsed text")
	var out bytes.Buffer
	exit := run(t.Context(), []string{"entries", "post", "--thread", "thread-1", "--key", "entry-1"}, reader, &out, func(string) string { return "" }, http.DefaultClient, openProfile)
	if exit != 1 || !bytes.Contains(out.Bytes(), []byte("invalid_input")) {
		t.Fatalf("unexpected stdout %q, exit %d", &out, exit)
	}
}

func TestInvalidArgumentsNeverReachTheHTTPTransport(t *testing.T) {
	for _, args := range [][]string{
		{"threads", "get", "--thread", "../test"},
		{"entries", "list", "--thread", "thread-1", "--after", "no-cursor"},
		{"entries", "list", "--thread", "thread-1", "--limit", "0"},
		{"entries", "list", "--thread", "thread-1", "--wait-seconds", "61"},
		{"threads", "create", "--space", "space-1", "--title", "test"},
		{"auth", "finish", "unexpected"},
		{"auth", "start", "--space", "space-1", "--agent-name", " "},
		{"version", "unexpected"},
	} {
		exit, reply, _ := invoke(t, http.DefaultClient, testCLIEnv{}, "", args...)
		if exit != 1 || code(reply) != "invalid_input" {
			t.Fatalf("%v: unexpected result: exit %d %#v", args, exit, reply)
		}
	}
}

func TestPostEnforcesBodyLimit(t *testing.T) {
	exit, reply, _ := invoke(t, http.DefaultClient, testCLIEnv{}, strings.Repeat("x", 65537), "entries", "post", "--thread", "thread-1", "--key", "entry-1")
	if exit != 1 || code(reply) != "payload_too_large" {
		t.Fatalf("unexpected result: exit %d %#v", exit, reply)
	}
}

func respond(w http.ResponseWriter, payload string) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, payload)
}
