package cli_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/cli"
)

func TestMessageLabelCommands(t *testing.T) {
	for _, test := range []struct {
		args []string
		want api.Request
	}{
		{[]string{"send", "#review", "Please review", "--label", "status=open", "--label", "detail=a,b=c", "--metadata", `{"ci":true}`},
			api.Request{Op: "send", Channel: "review", Text: "Please review", Labels: map[string]string{"status": "open", "detail": "a,b=c"}, Metadata: json.RawMessage(`{"ci":true}`)}},
		{[]string{"reply", "#review", "42", "Done", "--label", "status=closed"},
			api.Request{Op: "send", Channel: "review", ReplyTo: "42", Text: "Done", Labels: map[string]string{"status": "closed"}}},
		{[]string{"read", "#review", "--label", "status=open", "--label", "status=closed", "--label", "detail", "--after", "41"},
			api.Request{Op: "read", Channel: "review", After: "41", LabelFilters: []string{"status=open", "status=closed", "detail"}}},
		{[]string{"label", "#review", "42", "status=closed", "priority=high", "--unset", "detail", "--if", "status=open", "--if-unset", "priority"},
			api.Request{
				Op: "label", Channel: "review", Message: "42",
				Labels: map[string]string{"status": "closed", "priority": "high"},
				Unset:  []string{"detail"}, IfLabels: map[string]string{"status": "open"}, IfUnset: []string{"priority"},
			}},
		{[]string{"label", "#review", "42", "--unset", "detail"},
			api.Request{Op: "label", Channel: "review", Message: "42", Unset: []string{"detail"}}},
		{[]string{"label", "#review", "42", "--history"},
			api.Request{Op: "label_history", Channel: "review", Message: "42"}},
	} {
		var got api.Request
		connect := func(_ string, _ string, _ api.Session) (cli.Connection, error) {
			return &connection{do: func(_ context.Context, req api.Request) (api.Result, error) {
				got = req
				return api.Result{}, nil
			}}, nil
		}
		args := append([]string{"--server", "https://hive.example", "--human"}, test.args...)
		if _, err := execute(t, connect, args...); err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%v: got %#v and %v, want %#v", test.args, got, err, test.want)
		}
	}
}

func TestInvalidLabelSyntaxDoesNotContactHive(t *testing.T) {
	for _, args := range [][]string{
		{"send", "review", "test", "--label", "status"},
		{"send", "review", "test", "--label", "k=1", "--label", "k=2"},
		{"reply", "review", "42", "test", "--label", "k"},
		{"label", "review", "42"},
		{"label", "review", "42", "k=1", "--if", "k"},
		{"label", "review", "42", "k=1", "--history"},
		{"label", "review", "42", "--history", "--unset", "status"},
	} {
		_, err := execute(t, func(string, string, api.Session) (cli.Connection, error) {
			t.Fatalf("%v contacted Hive", args)
			return nil, nil
		}, append([]string{"--server", "https://hive.example", "--human"}, args...)...)
		if err == nil {
			t.Errorf("%v should have failed", args)
		}
	}
}
