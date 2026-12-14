package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK handles request dispatch and cancellation but has no public sender
// for custom notifications. Keep the same concurrency-safe writer as the SDK.
// Return the original connection so its protocol and cancellation hooks survive.
type eventTransport struct {
	sdk.Transport
	conn sdk.Connection
}

func (t *eventTransport) Connect(ctx context.Context) (sdk.Connection, error) {
	c, err := t.Transport.Connect(ctx)
	t.conn = c
	return c, err
}

// Run serves one local MCP connection for a single Hive identity.
func Run(ctx context.Context, transport sdk.Transport, version, webhookURL string, call callFunc) error {
	return run(ctx, transport, version, webhookURL, call, nil)
}

// RunCodex enables local listener tools only for a dedicated Codex session.
func RunCodex(ctx context.Context, transport sdk.Transport, version string, call callFunc, wake WakeCodex) error {
	return run(ctx, transport, version, "", call, wake)
}

func run(ctx context.Context, transport sdk.Transport, version, webhookURL string, call callFunc, wake WakeCodex) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	delivery := []string{"push", "poll"}
	if webhookURL != "" {
		if !ValidWebhookURL(webhookURL) {
			return errors.New("HIVE_MCP_WEBHOOK_URL must be an HTTPS callback without credentials or a fragment")
		}
		delivery = append(delivery, "webhook")
	}
	s := newServer(version, call, delivery)
	if wake != nil {
		registerCodex(ctx, s, call, wake)
	}
	t := &eventTransport{Transport: transport}
	registerStream(s, t, eventCalls(call))
	registerWebhooks(ctx, s, eventCalls(call), webhookURL)
	return s.Run(ctx, t)
}

type streamParams struct {
	pollParams
	HeartbeatMS *int64 `json:"heartbeatMs,omitempty"`
	id          jsonrpc.ID
}

type streamResult struct {
	sdk.ResultBase
	ResultType string `json:"resultType"`
}

func registerStream(s *sdk.Server, t *eventTransport, call callFunc) {
	// The custom handler receives only params. Capture the actual RPC ID,
	// never a value supplied by the caller in _meta.
	s.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if p, ok := req.GetParams().(*streamParams); ok && p != nil {
				p.id = req.GetID()
			}
			return next(ctx, method, req)
		}
	})
	if err := sdk.AddReceivingCustomMethod(s, "events/stream", func(ctx context.Context, ss *sdk.ServerSession, p *streamParams) (*streamResult, error) {
		if err := checkEvents(ss, p); err != nil {
			return nil, err
		}
		if !p.id.IsValid() || p.MaxEvents != nil || (p.HeartbeatMS != nil && *p.HeartbeatMS <= 0) {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected a stream request ID, optional positive heartbeatMs and no maxEvents"}
		}
		q, err := p.request()
		if err != nil {
			return nil, err
		}
		interval := 30000
		if p.HeartbeatMS != nil {
			interval = int(max(1000, min(60000, *p.HeartbeatMS)))
		}
		meta := sdk.Meta{sdk.MetaKeySubscriptionID: p.id.Raw()}
		notify := func(kind string, params map[string]any) error {
			params["_meta"] = meta
			b, err := json.Marshal(params)
			if err != nil {
				return err
			}
			return t.conn.Write(ctx, &jsonrpc.Request{Method: "notifications/events/" + kind, Params: b})
		}
		if err := stream(ctx, call, q, p.Name, interval, notify); err != nil {
			return nil, err
		}
		return &streamResult{ResultBase: sdk.ResultBase{Meta: meta}, ResultType: "complete"}, nil
	}); err != nil {
		panic(err)
	}
}

type notifier func(string, map[string]any) error

// Keep the heartbeat independent of the upstream RPC deadline. Only the
// writer loop advances the safe cursor, after sending the corresponding frame.
func stream(ctx context.Context, call callFunc, q api.Request, name string, interval int, notify notifier) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type frame struct {
		kind   string
		params map[string]any
	}
	frames := make(chan frame)
	done := make(chan error, 1)
	go func() {
		done <- produceEvents(ctx, call, q, name, interval, func(kind string, params map[string]any) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case frames <- frame{kind, params}:
				return nil
			}
		})
	}()
	var ticks <-chan time.Time
	var ticker *time.Ticker
	var cursor string
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			return err
		case <-ticks:
			if err := notify("heartbeat", map[string]any{"cursor": cursor}); err != nil {
				return err
			}
		case f := <-frames:
			if err := notify(f.kind, f.params); err != nil {
				return err
			}
			if f.kind == "terminated" {
				return nil
			}
			if next, ok := f.params["cursor"].(string); ok {
				cursor = next
			}
			d := time.Duration(interval) * time.Millisecond
			if ticker == nil {
				ticker = time.NewTicker(d)
				defer ticker.Stop()
				ticks = ticker.C
			} else {
				ticker.Reset(d)
			}
		}
	}
}

func produceEvents(ctx context.Context, call callFunc, q api.Request, name string, interval int, notify notifier) error {
	// A page has a single safe watermark. Fetch one occurrence at a time
	// so reconnecting after any notification never skips the rest of a page.
	q.Limit = 1
	started := time.Now()
	first := true
	backoff := time.Second
	for {
		r, err := call(ctx, replayRequest(q, started))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			err = eventError(err)
			if first {
				return err
			}
			var rpc *jsonrpc.Error
			if errors.As(err, &rpc) && (rpc.Code == -32024 || rpc.Code == -32026 || rpc.Code == jsonrpc.CodeInvalidParams) {
				return notify("terminated", map[string]any{"error": rpc})
			}
			if err := notify("error", map[string]any{"error": &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Hive unavailable, retrying"}}); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, time.Duration(interval)*time.Millisecond)
			continue
		}
		backoff = time.Second
		if first || r.Truncated {
			// A replayed occurrence must not be checkpointed by the active frame.
			cursor := r.Cursor
			if len(r.Notifications) > 0 {
				cursor = q.After
			}
			if err := notify("active", map[string]any{"cursor": cursor, "heartbeatMs": interval, "truncated": r.Truncated}); err != nil {
				return err
			}
		} else if len(r.Notifications) == 0 && !r.TimedOut {
			if err := notify("heartbeat", map[string]any{"cursor": r.Cursor}); err != nil {
				return err
			}
		}
		if len(r.Notifications) > 0 {
			e := toOccurrence(name, r.Notifications[0])
			if err := notify("event", map[string]any{"eventId": e.EventID, "name": e.Name, "timestamp": e.Timestamp, "data": e.Data, "cursor": r.Cursor}); err != nil {
				return err
			}
		}
		first = false
		q.After = r.Cursor
		q.TimeoutMS = 60000
		if r.HasMore {
			q.TimeoutMS = 0
		} else {
			q.MaxAgeMS = nil
		}
	}
}
