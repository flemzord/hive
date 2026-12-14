package mcp

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/client"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// WakeCodex queues a signal for the verified thread and channel IDs.
type WakeCodex func(ctx context.Context, thread, channel, kind string, ids []uint64) error

type listenerKey struct{ thread, channel, filter string }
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
	recent   map[string][]uint64 // Recent label transition IDs by Codex thread, across overlapping filters.
}

type listenInput struct {
	Channel      string   `json:"channel" jsonschema:"Channel ID or name"`
	LabelFilters []string `json:"label_filters,omitempty" jsonschema:"1 to 16 key or key=value filters. Values for one key are alternatives. All keys must match."`
}

type listenResult struct {
	LabelFilters []string `json:"label_filters,omitempty"`
	Channel      string   `json:"channel"`
	Listening    bool     `json:"listening"`
}

func registerCodex(ctx context.Context, s *sdk.Server, call callFunc, wake WakeCodex) {
	l := &codexListeners{ctx: ctx, call: call, wake: wake, active: make(map[listenerKey]*listener), attempts: make(map[string][]time.Time)}
	for name, description := range map[string]string{
		"hive_listen":   "Listen for future mentions in a joined channel, or supply label_filters to wake when a conversation starts matching. Each subscription is independent. Only on explicit user request. Can start paid Codex turns. Does not change preferences.",
		"hive_unlisten": "Stop all future Codex wakes for this channel in this thread, or specify label_filters to stop only that filter. Already queued turns are not canceled.",
	} {
		sdk.AddTool(s, &sdk.Tool{Name: name, Description: description}, func(ctx context.Context, req *sdk.CallToolRequest, in listenInput) (*sdk.CallToolResult, listenResult, error) {
			id := codexThreadID(req)
			ch := strings.TrimSpace(in.Channel)
			if id == "" || ch == "" {
				return nil, listenResult{}, errors.New("expected a Codex thread and a channel")
			}
			if in.LabelFilters != nil {
				if len(in.LabelFilters) == 0 || len(in.LabelFilters) > 16 {
					return nil, listenResult{}, errors.New("expected 1 to 16 label filters")
				}
				for _, f := range in.LabelFilters {
					if f == "" || strings.ContainsRune(f, 0) {
						return nil, listenResult{}, errors.New("invalid label filter")
					}
				}
				slices.Sort(in.LabelFilters)
				in.LabelFilters = slices.Compact(in.LabelFilters)
			}
			if name == "hive_unlisten" {
				return nil, l.stop(id, ch, in.LabelFilters), nil
			}
			result, err := l.start(context.WithValue(ctx, threadKey{}, id), ch, in.LabelFilters)
			return nil, result, err
		})
	}
}

func (l *codexListeners) stop(thread, channel string, filters []string) listenResult {
	l.control.Lock()
	defer l.control.Unlock()
	result := listenResult{Channel: channel, LabelFilters: filters}
	filter := strings.Join(filters, "\x00")
	var stopping []*listener
	l.mu.Lock()
	for key, w := range l.active {
		if key.thread != thread || (filter != "" && key.filter != filter) {
			continue
		}
		if key.channel == channel || strings.EqualFold(w.name, strings.TrimPrefix(channel, "#")) {
			result.Channel = key.channel
			w.cancel()
			stopping = append(stopping, w)
		}
	}
	l.mu.Unlock()
	for _, w := range stopping {
		<-w.done
	}
	return result
}

func (l *codexListeners) start(ctx context.Context, channel string, filters []string) (listenResult, error) {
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
	if res.Channel == nil || res.Channel.ID == "" || res.Channel.Archived {
		return listenResult{}, errors.New("expected an active channel")
	}
	key := listenerKey{CodexThread(ctx), res.Channel.ID, strings.Join(filters, "\x00")}
	req := api.Request{Op: "events", Channel: key.channel, EventKind: "mention"}
	if len(filters) > 0 {
		req.EventKind = "label_match"
		req.LabelFilters = filters
	} else if res.Channel.Level == "none" {
		return listenResult{}, errors.New("expected a channel with mentions enabled")
	}
	initial, err := l.call(ctx, req)
	if err != nil {
		return listenResult{}, err
	}
	if initial.Cursor == "" || initial.Me == nil || initial.Me.ID == "" {
		return listenResult{}, errors.New("update hived to enable event streaming")
	}
	req.After = initial.Cursor
	req.TimeoutMS = 60000
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return listenResult{}, err
	}
	result := listenResult{Channel: key.channel, Listening: true, LabelFilters: filters}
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
		return 0, errors.New("Codex wake limit reached (10 per hour), review pending work and listen again later")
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
			return errors.New("lost event cursor, review pending work manually")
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
		var events []uint64
		for _, n := range res.Notifications {
			id, err := strconv.ParseUint(n.ID, 10, 63)
			if err != nil || id == 0 || n.Kind != req.EventKind || n.Message.ChannelID != key.channel {
				return errors.New("unexpected event scope")
			}
			if req.EventKind == "label_match" {
				events = append(events, id)
				id, err = strconv.ParseUint(n.Message.ID, 10, 63)
				if err != nil || id == 0 || n.Message.Thread != "" {
					return errors.New("expected a label event on a conversation root")
				}
			}
			ids = append(ids, id)
		}
		ids, wait, err := l.reserve(key.thread, events, ids)
		if len(ids) == 0 {
			req.After = res.Cursor
			continue
		}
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
		if err := l.wake(ctx, key.thread, key.channel, req.EventKind, ids); err != nil {
			return err
		}
		req.After = res.Cursor
	}
	return ctx.Err()
}

// Reserve the thread budget before dispatch. Multiple active filters can match
// the same transition. Keep one page of recent event IDs to suppress overlaps.
func (l *codexListeners) reserve(thread string, events, ids []uint64) ([]uint64, time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(events) > 0 {
		fresh := events[:0]
		roots := ids[:0]
		for i, event := range events {
			if slices.Contains(l.recent[thread], event) || slices.Contains(fresh, event) {
				continue
			}
			fresh = append(fresh, event)
			if !slices.Contains(roots, ids[i]) {
				roots = append(roots, ids[i])
			}
		}
		events, ids = fresh, roots
		if len(ids) == 0 {
			return nil, 0, nil
		}
	}
	now := time.Now()
	wait, err := l.delay(thread, now)
	if err == nil && wait == 0 {
		l.attempts[thread] = append(l.attempts[thread], now)
		if len(events) > 0 {
			if l.recent == nil {
				l.recent = make(map[string][]uint64)
			}
			recent := append(l.recent[thread], events...)
			l.recent[thread] = recent[max(0, len(recent)-500):]
		}
	}
	return ids, wait, err
}
