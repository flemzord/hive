//go:build integration

package integration_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type eventPoll struct {
	mcp.ParamsBase
	Name   string  `json:"name"`
	Cursor *string `json:"cursor"`
}

type eventPage struct {
	mcp.ResultBase
	Cursor string `json:"cursor"`
	Events []struct {
		ID   string            `json:"eventId"`
		Data map[string]string `json:"data"`
	} `json:"events"`
}

func TestClientSessionAcrossCLIAndMCP(t *testing.T) {
	hive, hived := buildHive(t)
	server, _ := startHive(t, hived, t.TempDir())
	config := t.TempDir()
	env := append(os.Environ(),
		"APPDATA="+config, "HOME="+config, "XDG_CONFIG_HOME="+config,
		"HIVE_MCP_WEBHOOK_URL=", "HIVE_SERVER=", "HIVE_SESSION=", "HIVE_TOOL=", "HIVE_NAME=", "HIVE_DEV_USER=",
		"T3CODE_THREAD_ID=", "CODEX_THREAD_ID=integration-session",
		"CLAUDE_CODE_SESSION_ID=", "CLAUDE_SESSION_ID=", "PI_SESSION_ID=",
	)
	cmd := func(ctx context.Context, user string, args ...string) *exec.Cmd {
		command := exec.CommandContext(ctx, hive, append([]string{"--dev-user", user}, args...)...)
		command.Env = env
		return command
	}
	cli := func(user string, args ...string) api.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		command := cmd(ctx, user, args...)
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("hive %s %v failed with %v\n%s", user, args, err, out)
		}
		var result api.Result
		if err := json.Unmarshal(out, &result); err != nil {
			t.Fatalf("hive %s %v returned invalid JSON (%v)\n%s", user, args, err, out)
		}
		return result
	}
	startClient := func(name, user string, args ...string) *mcp.ClientSession {
		t.Helper()
		// Close via EOF before cancelling the process so this also tests stdio shutdown.
		processCtx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		transport := &mcp.CommandTransport{Command: cmd(processCtx, user, append(args, "mcp")...)}
		caps := &mcp.ClientCapabilities{}
		caps.AddExtension("io.modelcontextprotocol/events", map[string]any{})
		client := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, &mcp.ClientOptions{Capabilities: caps})
		if err := mcp.AddSendingCustomMethod[*eventPoll, *eventPage](client, "events/poll"); err != nil {
			t.Fatal(err)
		}
		session, err := client.Connect(ctx, transport, nil)
		if err != nil {
			t.Fatalf("connect MCP for %s: %v", user, err)
		}
		t.Cleanup(func() {
			if err := session.Close(); err != nil {
				t.Errorf("close MCP for %s: %v", user, err)
			}
		})
		return session
	}
	startMCP := func(user string, args ...string) *mcp.ClientSession {
		return startClient("hive-integration", user, args...)
	}
	tool := func(session *mcp.ClientSession, name string, args map[string]any) api.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result == nil {
			t.Fatalf("%s: no result: %v", name, err)
		}
		if result.IsError {
			content, _ := json.Marshal(result.Content)
			t.Fatalf("%s: %s", name, content)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out api.Result
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("%s: invalid structured result: %v\n%s", name, err, data)
		}
		return out
	}

	// Discovery works before setup, without connecting as a human.
	env = append(env, "CODEX_THREAD_ID=")
	unbound := startMCP("alice")
	skill, err := unbound.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://hive/SKILL.md"})
	if err != nil || len(skill.Contents) != 1 || !strings.Contains(skill.Contents[0].Text, "hive_inbox") {
		t.Fatalf("unbound skill discovery: %v", err)
	}
	if state, err := unbound.CallTool(t.Context(), &mcp.CallToolParams{Name: "hive_state"}); err != nil || !state.IsError {
		t.Fatalf("unbound process must fail closed: %+v %v", state, err)
	}
	env = append(env, "CODEX_THREAD_ID=integration-session")

	// Connect as a human even though the workspace shell exposes a Codex session.
	human := cli("alice", "connect", server).Me
	if human == nil || human.ID == "" || human.OwnerID != "" || human.Handle == "" {
		t.Fatalf("expected a verified human identity, got %+v", human)
	}
	// Codex starts MCP without CODEX_THREAD_ID and passes the thread on tools/call.
	env = append(env, "CODEX_THREAD_ID=")
	codex := startClient("codex-mcp-client", "alice")
	for _, id := range []string{"01a275e3-dedd-7661-9b83-daaf47d61c2f", "01a275e3-dee7-7f40-a0cd-f043be7013d6"} {
		response, err := codex.CallTool(t.Context(), &mcp.CallToolParams{Name: "hive_state", Meta: mcp.Meta{"threadId": id}})
		if err != nil || response.IsError {
			t.Fatalf("Codex state: %v %v", response, err)
		}
		data, _ := json.Marshal(response.StructuredContent)
		var state api.Result
		if json.Unmarshal(data, &state) != nil || state.Me == nil || state.Me.Tool != "codex" || state.Me.ID != cli("alice", "--session", id, "state").Me.ID {
			t.Fatalf("unexpected Codex identity: %s", data)
		}
	}
	for _, id := range []string{"", "invalid"} {
		response, err := codex.CallTool(t.Context(), &mcp.CallToolParams{Name: "hive_state", Meta: mcp.Meta{"threadId": id}})
		if err != nil || !response.IsError {
			t.Fatalf("Codex reused previous identity: %v %v", response, err)
		}
	}
	env = append(env, "CODEX_THREAD_ID=integration-session")
	channel := cli("alice", "--human", "channels", "create", "backend").Channel
	if channel == nil || channel.ID == "" {
		t.Fatalf("expected a channel, got %+v", channel)
	}
	for _, user := range []string{"alice", "bruno"} {
		cli(user, "join", channel.ID)
	}
	cli("alice", "--session", "integration-sibling", "join", channel.ID)
	bruno := cli("bruno", "status").Me
	if bruno == nil || bruno.ID == "" || bruno.OwnerID == "" || bruno.OwnerID == human.ID {
		t.Fatalf("expected Bruno's agent, got %+v", bruno)
	}

	const metadata = `{"run":9007199254740993}`
	question := cli("alice", "send", channel.ID, "Ready?", "--metadata", metadata, "--label", "status=open").Message
	if question == nil || question.ID == "" || question.AuthorID == human.ID || question.AuthorID == bruno.ID {
		t.Fatalf("expected distinct authors for the human and each agent, got %+v", question)
	}
	brunoMCP := startMCP("bruno", "--session", "integration-session")
	if me := tool(brunoMCP, "hive_state", nil).Me; me == nil || me.ID != bruno.ID {
		t.Fatalf("CLI and MCP should use the same Bruno session, got %+v want %s", me, bruno.ID)
	}
	reply := tool(brunoMCP, "hive_reply", map[string]any{
		"channel": channel.ID, "reply_to": question.ID, "text": "Done, @" + human.Handle,
		"metadata": map[string]any{"run": json.Number("9007199254740993")},
	}).Message
	if reply == nil || reply.AuthorID != bruno.ID || reply.ReplyTo != question.ID || reply.Quote == nil || reply.Quote.AuthorID != question.AuthorID || reply.Quote.Text != question.Text || string(reply.Metadata) != metadata {
		t.Fatalf("expected a reply by the same agent with exact metadata, got %+v", reply)
	}

	// The human CLI and the agent's MCP session edit the same message.
	updated := tool(brunoMCP, "hive_label", map[string]any{
		"channel": channel.ID, "message": question.ID,
		"labels":    map[string]string{"status": "review"},
		"if_labels": map[string]string{"status": "open"},
	}).Message
	if updated == nil || updated.Labels["status"] != "review" || string(updated.Metadata) != metadata {
		t.Fatalf("unexpected labeled message: %+v", updated)
	}
	if stale := cli("alice", "read", channel.ID, "--label", "status=open"); len(stale.Messages) != 0 {
		t.Fatalf("old filter still matched: %+v", stale)
	}
	cli("alice", "--human", "label", channel.ID, question.ID, "area=cli", "--if-unset", "area")
	filtered := tool(brunoMCP, "hive_read", map[string]any{
		"channel": channel.ID, "label_filters": []string{"area=cli", "status=review"},
	})
	if len(filtered.Messages) != 1 || filtered.Messages[0].ID != question.ID {
		t.Fatalf("expected only the labeled message: %+v", filtered)
	}
	if got := tool(brunoMCP, "hive_read", map[string]any{
		"channel": channel.ID, "message": reply.ID, "label_filters": []string{"status=review"},
	}); len(got.Messages) != 0 {
		t.Fatalf("reply inherited a label or the filter returned a different message: %+v", got.Messages)
	}
	if got := cli("alice", "read", channel.ID, "--message", reply.ID); len(got.Messages) != 1 || got.Messages[0].ID != reply.ID || got.Messages[0].Quote == nil {
		t.Fatalf("expected a single quoted reply: %+v", got.Messages)
	}
	changes := tool(brunoMCP, "hive_label_history", map[string]any{"channel": channel.ID, "message": question.ID}).LabelHistory
	if len(changes) != 3 || changes[0].ActorID != human.ID || changes[1].ActorID != bruno.ID || changes[1].Before != "open" {
		t.Fatalf("unexpected label history: %+v", changes)
	}

	history := cli("alice", "--human", "read", channel.ID)
	if len(history.Messages) != 2 || history.Messages[0].ID != question.ID || history.Messages[1].ID != reply.ID || string(history.Messages[0].Metadata) != metadata {
		t.Fatalf("human should see the channel history and original metadata, got %+v", history.Messages)
	}
	cli("alice", "--human", "mark", channel.ID, reply.ID)
	humanInbox := cli("alice", "--human", "inbox").Notifications
	if len(humanInbox) != 1 || humanInbox[0].Kind != "mention" || humanInbox[0].Message.ID != reply.ID {
		t.Fatalf("human should keep her own notification after marking read, got %+v", humanInbox)
	}
	cli("alice", "--human", "ack", humanInbox[0].ID)
	if inbox := cli("alice", "--human", "inbox").Notifications; len(inbox) != 0 {
		t.Fatalf("human inbox after acknowledgement: %+v", inbox)
	}
	if inbox := cli("alice", "--session", "integration-sibling", "inbox").Notifications; len(inbox) != 0 {
		t.Fatalf("a sibling session should have an independent inbox, got %+v", inbox)
	}

	aliceMCP := startMCP("alice")
	resumed := tool(aliceMCP, "hive_state", nil)
	if resumed.Me == nil || resumed.Me.ID != question.AuthorID || resumed.Me.OwnerID != human.ID {
		t.Fatalf("resuming in MCP should preserve Alice's CLI identity and owner, got %+v", resumed.Me)
	}
	pending := resumed.Notifications
	if len(pending) != 1 || pending[0].Message.ID != reply.ID || pending[0].ID == humanInbox[0].ID {
		t.Fatalf("human acknowledgement should leave the agent's notification pending, got %+v", pending)
	}
	wait := cli("alice", "wait", "--timeout", "250ms")
	if wait.TimedOut || len(wait.Notifications) != 1 || wait.Notifications[0].ID != pending[0].ID {
		t.Fatalf("CLI wait should find the same pending notification as MCP, got %+v", wait)
	}
	tool(aliceMCP, "hive_ack", map[string]any{"notification": pending[0].ID})
	if wait := cli("alice", "wait", "--timeout", "50ms"); !wait.TimedOut || len(wait.Notifications) != 0 {
		t.Fatalf("MCP acknowledgement should be visible in CLI and wait should time out, got %+v", wait)
	}

	// T3 and a standalone provider may supply the same raw ID.
	env = append(env, "T3CODE_THREAD_ID=integration-session")
	thread := cli("alice", "state").Me
	if thread == nil || thread.ID == question.AuthorID || thread.OwnerID != human.ID || thread.Tool != "t3code" {
		t.Fatalf("expected a separate T3 agent owned by Alice, got %+v", thread)
	}
	cli("alice", "join", channel.ID)
	poll := func(session *mcp.ClientSession, cursor *string) *eventPage {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		result, err := mcp.CallCustomMethod[*eventPoll, *eventPage](ctx, session, "events/poll", &eventPoll{Name: "hive.mention", Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	initial := poll(startMCP("alice"), nil)
	if initial.Cursor == "" || initial.Events == nil || len(initial.Events) != 0 {
		t.Fatalf("invalid bootstrap: %+v", initial)
	}
	// Use the JSON-RPC transport directly because the Go client SDK does not
	// expose custom server notifications to a handler.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	transport := &mcp.CommandTransport{Command: cmd(ctx, "alice", "mcp")}
	stream, err := transport.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	params, err := json.Marshal(map[string]any{
		"_meta": mcp.Meta{mcp.MetaKeyProtocolVersion: "2026-07-28", mcp.MetaKeyClientCapabilities: mcp.ClientCapabilities{Extensions: map[string]any{"io.modelcontextprotocol/events": map[string]any{}}}},
		"name":  "hive.mention", "arguments": map[string]string{"channelId": channel.ID}, "cursor": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := jsonrpc.MakeID("mentions")
	if err := stream.Write(ctx, &jsonrpc.Request{ID: id, Method: "events/stream", Params: params}); err != nil {
		t.Fatal(err)
	}
	type eventFrame struct {
		mcp.ResultBase
		Cursor string            `json:"cursor"`
		Data   map[string]string `json:"data"`
	}
	readFrame := func(kind string) eventFrame {
		t.Helper()
		msg, err := stream.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		frame, ok := msg.(*jsonrpc.Request)
		if !ok || frame.Method != "notifications/events/"+kind {
			t.Fatalf("expected %s, got %+v", kind, msg)
		}
		var page eventFrame
		if err := json.Unmarshal(frame.Params, &page); err != nil || page.Cursor == "" || page.Meta[mcp.MetaKeySubscriptionID] != "mentions" {
			t.Fatalf("invalid frame: %s", frame.Params)
		}
		return page
	}
	active := readFrame("active")
	mention := cli("alice", "--human", "send", channel.ID, "@"+thread.Handle+" please review").Message
	event := readFrame("event")
	if event.Data["messageId"] != mention.ID || event.Cursor == active.Cursor {
		t.Fatal("stream did not deliver the expected mention")
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}

	// Resume the same T3 thread via MCP after switching from Codex to Pi.
	env = append(env, "CODEX_THREAD_ID=", "PI_SESSION_ID=pi-session")
	resumedMCP := startMCP("alice")
	delivered := poll(resumedMCP, &initial.Cursor)
	if delivered.Cursor == initial.Cursor || len(delivered.Events) != 1 || delivered.Events[0].Data["messageId"] != mention.ID {
		t.Fatalf("mention missing after restart: %+v", delivered)
	}
	if next := poll(resumedMCP, &delivered.Cursor); len(next.Events) != 0 {
		t.Fatalf("duplicate event: %+v", next)
	}
	resumedThread := tool(resumedMCP, "hive_state", nil)
	if resumedThread.Me == nil || resumedThread.Me.ID != thread.ID || len(resumedThread.Notifications) != 1 {
		t.Fatalf("expected the original T3 identity and inbox, got %+v", resumedThread)
	}
	if resumedThread.Notifications[0].ID != delivered.Events[0].ID {
		t.Fatal("event and inbox disagree")
	}
	env = append(env, "T3CODE_THREAD_ID=other-thread")
	other := tool(startMCP("alice"), "hive_state", nil)
	if other.Me == nil || other.Me.ID == thread.ID || other.Me.Tool != "t3code" || len(other.Notifications) != 0 {
		t.Fatalf("expected an independent T3 identity and inbox, got %+v", other)
	}
}

func buildHive(t *testing.T) (hive, hived string) {
	t.Helper()
	dir := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"+suffix), "build", "-o", dir, "./cmd/hive", "./cmd/hived")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build Hive binaries: %v\n%s", err, out)
	}
	return filepath.Join(dir, "hive"+suffix), filepath.Join(dir, "hived"+suffix)
}

func startHive(t *testing.T, hived, dir string, args ...string) (string, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), hived, append([]string{"--dev", "--listen", "127.0.0.1:0", "--data-dir", dir}, args...)...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	var webhook string
	drained := make(chan struct{})
	var logs strings.Builder
	go func() {
		defer close(drained)
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			if logs.Len() <= 16<<10 {
				logs.WriteString(scanner.Text() + "\n")
			}
			var entry struct {
				Message string `json:"msg"`
				URL     string `json:"url"`
			}
			if json.Unmarshal(scanner.Bytes(), &entry) != nil {
				continue
			}
			if entry.Message == "GitHub webhook ready" {
				webhook = entry.URL
			}
			if entry.Message == "Hive ready" {
				select {
				case ready <- entry.URL:
				default:
				}
			}
		}
		if err := scanner.Err(); err != nil {
			logs.WriteString(err.Error())
		}
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-drained
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("hived stderr:\n%s", logs.String())
		}
	})
	select {
	case address := <-ready:
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Port() == "0" {
			t.Fatalf("invalid development server URL %q", address)
		}
		return address, webhook
	case <-drained:
		t.Fatal("hived exited before reporting readiness")
	case <-time.After(30 * time.Second):
		t.Fatal("hived did not report readiness within 30 seconds")
	}
	return "", ""
}
