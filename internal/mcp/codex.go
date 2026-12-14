package mcp

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// WakeCodex queues a signal for the verified thread and channel IDs.
type WakeCodex func(ctx context.Context, thread, channel string, notifications []uint64) error

type listenerKey struct{ thread, channel string }
type listener struct {
	name   string
	cancel context.CancelFunc
	done   chan struct{}
}
type codexListeners struct {
	ctx      context.Context
	call     callFunc
	wake     WakeCodex
	control  sync.Mutex // Serialize start and stop even while resolving a channel.
	mu       sync.Mutex
	active   map[listenerKey]*listener
	attempts map[string][]time.Time
}

type listenResult struct {
	Channel   string `json:"channel"`
	Listening bool   `json:"listening"`
}

func registerCodex(ctx context.Context, s *sdk.Server, call callFunc, wake WakeCodex) {
	l := &codexListeners{ctx: ctx, call: call, wake: wake, active: make(map[listenerKey]*listener), attempts: make(map[string][]time.Time)}
	for name, description := range map[string]string{
		"hive_listen":   "Start listening for future mentions in a joined channel. Only on explicit user request. Can start paid Codex turns. Does not change preferences.",
		"hive_unlisten": "Stop future Codex wakes for this channel in this thread. Already queued turns are not canceled.",
	} {
		sdk.AddTool(s, &sdk.Tool{Name: name, Description: description}, func(ctx context.Context, req *sdk.CallToolRequest, in channelInput) (*sdk.CallToolResult, listenResult, error) {
			id := codexThreadID(req)
			ch := strings.TrimSpace(in.Channel)
			if id == "" || ch == "" {
				return nil, listenResult{}, errors.New("expected a Codex thread and a channel")
			}
			if name == "hive_unlisten" {
				return nil, l.stop(id, ch), nil
			}
			result, err := l.start(context.WithValue(ctx, threadKey{}, id), ch)
			return nil, result, err
		})
	}
}

func (l *codexListeners) stop(thread, channel string) listenResult {
	l.control.Lock()
	defer l.control.Unlock()
	l.mu.Lock()
	for key, w := range l.active {
		if key.thread == thread && (key.channel == channel || strings.EqualFold(w.name, strings.TrimPrefix(channel, "#"))) {
			w.cancel()
			l.mu.Unlock()
			<-w.done
			return listenResult{Channel: key.channel}
		}
	}
	l.mu.Unlock()
	return listenResult{Channel: channel}
}

func (l *codexListeners) start(ctx context.Context, channel string) (listenResult, error) {
	l.control.Lock()
	defer l.control.Unlock()
	if err := ctx.Err(); err != nil {
		return listenResult{}, err
	}
	// Resolve names once. Reading does not mark messages read. The scoped
	// event cursor additionally checks membership, even in public channels.
	res, err := l.call(ctx, api.Request{Op: "read", Channel: channel, Limit: 1})
	if err != nil {
		return listenResult{}, err
	}
	if res.Channel == nil || res.Channel.ID == "" || res.Channel.Archived || res.Channel.Level == "none" {
		return listenResult{}, errors.New("expected an active channel with mentions enabled")
	}
	key := listenerKey{CodexThread(ctx), res.Channel.ID}
	req := api.Request{Op: "events", Channel: key.channel, EventKind: "mention"}
	initial, err := l.call(ctx, req)
	if err != nil {
		return listenResult{}, err
	}
	if initial.Cursor == "" || initial.Me == nil || initial.Me.ID == "" {
		return listenResult{}, errors.New("update hived to enable mention streaming")
	}
	req.After = initial.Cursor
	req.TimeoutMS = 60000
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return listenResult{}, err
	}
	result := listenResult{Channel: key.channel, Listening: true}
	if l.active[key] != nil {
		return result, nil
	}
	if _, err := l.delay(key.thread, time.Now()); err != nil {
		return listenResult{}, err
	}
	// A tool call ends immediately. The listener belongs to the MCP session.
	life, cancel := context.WithCancel(context.WithValue(l.ctx, threadKey{}, key.thread))
	w := &listener{name: res.Channel.Name, cancel: cancel, done: make(chan struct{})}
	l.active[key] = w
	go func() {
		defer cancel()
		if err := l.follow(life, key, req); err != nil && life.Err() == nil {
			log.Printf("Hive Codex listener stopped for %s: %v", key.channel, err)
		}
		l.mu.Lock()
		delete(l.active, key)
		close(w.done)
		l.mu.Unlock()
	}()
	return result, nil
}

// Called under mu. Stopping or replacing a listener does not reset a
// thread's budget. A failed queue can still have persisted its message.
func (l *codexListeners) delay(thread string, now time.Time) (time.Duration, error) {
	history := l.attempts[thread]
	for len(history) > 0 && now.Sub(history[0]) >= time.Hour {
		history = history[1:]
	}
	l.attempts[thread] = history
	if len(history) >= 10 {
		return 0, errors.New("Codex wake limit reached (10 per hour), check hive_inbox and listen again later")
	}
	if len(history) > 0 {
		return max(0, 15*time.Second-now.Sub(history[len(history)-1])), nil
	}
	return 0, nil
}

func (l *codexListeners) follow(ctx context.Context, key listenerKey, req api.Request) error {
	backoff := time.Second
	for ctx.Err() == nil {
		res, err := l.call(ctx, req)
		if err != nil {
			if client.RetryEventRequest(err) {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(backoff):
				}
				backoff = min(30*time.Second, 2*backoff)
				continue
			}
			return err
		}
		backoff = time.Second
		if res.Cursor == "" || res.Truncated {
			return errors.New("lost event cursor, check hive_inbox")
		}
		if len(res.Notifications) == 0 {
			if !res.TimedOut && res.Cursor == req.After {
				return errors.New("server does not support event waits")
			}
			req.After = res.Cursor
			continue
		}
		if res.Cursor == req.After {
			return errors.New("non-advancing event cursor")
		}
		ids := make([]uint64, 0, len(res.Notifications))
		for _, n := range res.Notifications {
			id, err := strconv.ParseUint(n.ID, 10, 63)
			if err != nil || id == 0 || n.Kind != "mention" || n.Message.ChannelID != key.channel {
				return errors.New("unexpected mention scope")
			}
			ids = append(ids, id)
		}
		l.mu.Lock()
		now := time.Now()
		wait, err := l.delay(key.thread, now)
		if err == nil && wait == 0 {
			l.attempts[key.thread] = append(l.attempts[key.thread], now)
		}
		l.mu.Unlock()
		if err != nil {
			return err
		}
		if wait > 0 {
			// Re-read from the previous cursor after cooldown to coalesce bursts
			// and recheck channel access before dispatch.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := l.wake(ctx, key.thread, key.channel, ids); err != nil {
			return err
		}
		req.After = res.Cursor
	}
	return ctx.Err()
}
