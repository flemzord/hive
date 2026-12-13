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
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientSessionAcrossCLIAndMCP(t *testing.T) {
	hive, hived := buildHive(t)
	server := startHive(t, hived)
	config := t.TempDir()
	env := append(os.Environ(),
		"APPDATA="+config, "HOME="+config, "XDG_CONFIG_HOME="+config,
		"HIVE_SERVER=", "HIVE_SESSION=", "HIVE_TOOL=", "HIVE_NAME=", "HIVE_DEV_USER=",
		"CODEX_THREAD_ID=integration-session",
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
	startMCP := func(user string, args ...string) *mcp.ClientSession {
		t.Helper()
		// Close via EOF before cancelling the process so this also tests stdio shutdown.
		processCtx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		transport := &mcp.CommandTransport{Command: cmd(processCtx, user, append(args, "mcp")...)}
		session, err := mcp.NewClient(&mcp.Implementation{Name: "hive-integration", Version: "1"}, nil).Connect(ctx, transport, nil)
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

	// Connect as a human even though the workspace shell exposes a Codex session.
	human := cli("alice", "connect", server).Me
	if human == nil || human.ID == "" || human.OwnerID != "" || human.Handle == "" {
		t.Fatalf("expected a verified human identity, got %+v", human)
	}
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
	question := cli("alice", "send", channel.ID, "Ready?", "--metadata", metadata).Message
	if question == nil || question.ID == "" || question.AuthorID == human.ID || question.AuthorID == bruno.ID {
		t.Fatalf("expected distinct authors for the human and each agent, got %+v", question)
	}
	brunoMCP := startMCP("bruno", "--session", "integration-session")
	if me := tool(brunoMCP, "hive_state", nil).Me; me == nil || me.ID != bruno.ID {
		t.Fatalf("CLI and MCP should use the same Bruno session, got %+v want %s", me, bruno.ID)
	}
	reply := tool(brunoMCP, "hive_reply", map[string]any{
		"channel": channel.ID, "thread": question.ID, "text": "Done, @" + human.Handle,
		"metadata": map[string]any{"run": json.Number("9007199254740993")},
	}).Message
	if reply == nil || reply.AuthorID != bruno.ID || reply.Thread != question.ID || string(reply.Metadata) != metadata {
		t.Fatalf("expected a reply by the same agent with exact metadata, got %+v", reply)
	}

	history := cli("alice", "--human", "read", channel.ID, "--thread", question.ID)
	if len(history.Messages) != 2 || history.Messages[0].ID != question.ID || history.Messages[1].ID != reply.ID || string(history.Messages[0].Metadata) != metadata {
		t.Fatalf("human should see the shared thread and original metadata, got %+v", history.Messages)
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

func startHive(t *testing.T, hived string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), hived, "--dev", "--listen", "127.0.0.1:0", "--data-dir", t.TempDir())
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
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
			if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Message == "Hive ready" {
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
		return address
	case <-drained:
		t.Fatal("hived exited before reporting readiness")
	case <-time.After(30 * time.Second):
		t.Fatal("hived did not report readiness within 30 seconds")
	}
	return ""
}
