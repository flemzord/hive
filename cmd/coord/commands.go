package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/formancehq/slack-agent/internal/publish"
)

type command struct {
	action string
	method string
	path   string
	query  url.Values
	form   url.Values
	body   []byte
	key    string
}

type operation struct {
	method string
	path   string
	ids    []string
	bodies map[string]string
	query  map[string]string
	stdin  bool
	mutate bool
}

var operations = map[string]operation{
	"spaces list":    {method: "GET", path: "/spaces", query: resourcePage},
	"threads list":   {method: "GET", path: "/spaces/{space}/threads", ids: []string{"space"}, query: resourcePage},
	"threads get":    {method: "GET", path: "/threads/{thread}", ids: threadID},
	"threads create": {method: "POST", path: "/spaces/{space}/threads", ids: []string{"space"}, bodies: map[string]string{"title": "title"}, mutate: true},
	"entries list":   {method: "GET", path: "/threads/{thread}/entries", ids: threadID, query: map[string]string{"after": "after", "limit": "limit", "wait-seconds": "wait_seconds"}},
	"entries post":   {method: "POST", path: "/threads/{thread}/entries", ids: threadID, stdin: true, mutate: true},
	"mentions list":  {method: "GET", path: "/threads/{thread}/mentions", ids: threadID, query: map[string]string{"after": "after", "limit": "limit"}},
	"reply wait":     {method: "POST", path: "/threads/{thread}/reply-waits", ids: threadID, bodies: map[string]string{"entry": "entry_id", "recipient": "recipient_id", "recipient-kind": "recipient_kind", "deadline": "deadline_at"}},
	"tasks list":     {method: "GET", path: "/threads/{thread}/tasks", ids: threadID, query: resourcePage},
	"tasks create":   {method: "POST", path: "/threads/{thread}/tasks", ids: threadID, bodies: map[string]string{"title": "title", "source-entry": "source_entry_id"}, mutate: true},
	"tasks claim":    {method: "POST", path: "/threads/{thread}/tasks/{task}/claims", ids: taskIDs, mutate: true},
	"tasks renew":    {method: "POST", path: "/threads/{thread}/tasks/{task}/renewals", ids: taskIDs, bodies: map[string]string{"generation": "generation"}, mutate: true},
	"tasks close":    {method: "POST", path: "/threads/{thread}/tasks/{task}/closure", ids: taskIDs, bodies: map[string]string{"generation": "generation"}, mutate: true},
	"resume read":    {method: "GET", path: "/threads/{thread}/resume", ids: threadID, query: map[string]string{"limit": "limit", "wait-seconds": "wait_seconds"}},
	"resume ack":     {method: "PUT", path: "/threads/{thread}/read-position", ids: threadID, bodies: map[string]string{"through": "through"}},
	"resume list":    {method: "GET", path: "/threads/{thread}/read-positions", ids: threadID},
	"timeline copy":  {method: "GET", path: "/threads/{thread}/timeline", ids: threadID},
}

var (
	threadID     = []string{"thread"}
	taskIDs      = []string{"thread", "task"}
	resourcePage = map[string]string{"limit": "limit", "cursor": "cursor"}
)

func parseCommand(args []string, stdin io.Reader) (command, *failure) {
	bad := &failure{Code: "invalid_input"}
	if len(args) == 1 && args[0] == "version" {
		return command{action: "version"}, nil
	}
	if len(args) < 2 {
		return command{}, bad
	}
	action := args[0] + " " + args[1]
	switch action {
	case "auth start", "auth finish":
		return parseAuth(action, args[2:])
	default:
		op, ok := operations[action]
		if !ok {
			return command{}, bad
		}
		cmd, problem := parseProduct(op, args[2:], stdin)
		return cmd, problem
	}
}

func parseAuth(action string, args []string) (command, *failure) {
	bad := &failure{Code: "invalid_input"}
	if action == "auth finish" {
		if len(args) != 0 {
			return command{}, bad
		}
		return command{action: action}, nil
	}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	space := fs.String("space", "", "")
	agent := fs.String("agent-name", "", "")
	readOnly := fs.Bool("read-only", false, "")
	if fs.Parse(args) != nil || fs.NArg() != 0 || !publish.ValidID(*space) ||
		strings.TrimSpace(*agent) == "" || len(*agent) > 128 {
		return command{}, bad
	}
	form := url.Values{
		"client_id":  {"coord"},
		"space_id":   {*space},
		"agent_name": {*agent},
		"write":      {strconv.FormatBool(!*readOnly)},
	}
	return command{action: action, form: form}, nil
}

func parseProduct(op operation, args []string, stdin io.Reader) (command, *failure) {
	bad := &failure{Code: "invalid_input"}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for _, k := range op.ids {
		fs.String(k, "", "")
	}
	for k := range op.bodies {
		fs.String(k, "", "")
	}
	for k := range op.query {
		fs.String(k, "", "")
	}
	key := ""
	if op.mutate {
		fs.StringVar(&key, "key", "", "")
	}
	if fs.Parse(args) != nil || fs.NArg() != 0 || (op.mutate && (key == "" || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00"))) {
		return command{}, bad
	}
	values := make(map[string]string)
	fs.Visit(func(f *flag.Flag) { values[f.Name] = f.Value.String() })
	path := op.path
	for _, k := range op.ids {
		id := values[k]
		if !publish.ValidID(id) {
			return command{}, bad
		}
		path = strings.ReplaceAll(path, "{"+k+"}", id)
	}
	query := url.Values{}
	for k, wire := range op.query {
		if value, ok := values[k]; ok {
			if !validArgument(k, value) {
				return command{}, bad
			}
			query.Set(wire, value)
		}
	}
	params := make(map[string]string, len(op.bodies))
	for k, wire := range op.bodies {
		value := values[k]
		if !validArgument(k, value) {
			return command{}, bad
		}
		params[wire] = value
	}
	var body []byte
	switch {
	case op.stdin:
		data, err := io.ReadAll(io.LimitReader(stdin, requestLimit+1))
		if err != nil {
			return command{}, bad
		}
		if len(data) > requestLimit {
			return command{}, &failure{Code: "payload_too_large"}
		}
		body = bytes.TrimSpace(data)
		if len(body) == 0 || body[0] != '{' || !json.Valid(body) {
			return command{}, bad
		}
	case op.method == http.MethodPost || op.method == http.MethodPut:
		body, _ = json.Marshal(params)
	}
	return command{method: op.method, path: path, query: query, body: body, key: key}, nil
}

func validArgument(key, value string) bool {
	if strings.TrimSpace(value) == "" || len(value) > 16<<10 {
		return false
	}
	switch key {
	case "entry", "recipient", "source-entry":
		return publish.ValidID(value)
	case "recipient-kind":
		return value == "person" || value == "agent"
	case "after", "generation", "through", "limit", "wait-seconds":
		number, err := strconv.ParseUint(value, 10, 64)
		return err == nil && (key != "limit" || number >= 1 && number <= 100) &&
			(key != "wait-seconds" || number <= 60)
	case "deadline":
		_, err := time.Parse(time.RFC3339, value)
		return err == nil
	default:
		return true
	}
}
