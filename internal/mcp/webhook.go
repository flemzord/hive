package mcp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ValidWebhookURL checks the operator's single trusted callback. The pin
// explicitly permits private HTTPS endpoints, including those on a tailnet.
func ValidWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.HasPrefix(raw, "https://") && u.Hostname() != "" && u.User == nil && !strings.Contains(raw, "#")
}

type webhookParams struct {
	pollParams
	Delivery struct {
		Mode   string `json:"mode,omitempty"`
		URL    string `json:"url"`
		Secret string `json:"secret,omitempty"`
	} `json:"delivery"`
	TTL *int64 `json:"ttlMs,omitempty"`
}

type webhookResult struct {
	sdk.ResultBase
	ResultType    string    `json:"resultType"`
	ID            string    `json:"id"`
	RefreshBefore time.Time `json:"refreshBefore"`
	Cursor        string    `json:"cursor"`
	Truncated     bool      `json:"truncated"`
}

type unsubscribeResult struct {
	sdk.ResultBase
	ResultType string `json:"resultType"`
}

type webhooks struct {
	ctx    context.Context
	call   callFunc
	url    string
	client *http.Client
	mu     sync.Mutex
	live   map[string]*webhook
}

type webhook struct {
	id       string
	cancel   context.CancelFunc
	timer    *time.Timer
	expires  time.Time
	cursor   string
	secret   []byte
	previous []byte
	rotated  time.Time
}

func newWebhooks(ctx context.Context, call callFunc, pin string) *webhooks {
	return &webhooks{ctx: ctx, call: call, url: pin, live: make(map[string]*webhook), client: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func registerWebhooks(ctx context.Context, s *sdk.Server, call callFunc, pin string) {
	if !ValidWebhookURL(pin) {
		return
	}
	w := newWebhooks(ctx, call, pin)
	if err := sdk.AddReceivingCustomMethod(s, "events/subscribe", func(ctx context.Context, ss *sdk.ServerSession, p *webhookParams) (*webhookResult, error) {
		if err := checkEvents(ss, p); err != nil {
			return nil, err
		}
		return w.subscribe(ctx, p)
	}); err != nil {
		panic(err)
	}
	if err := sdk.AddReceivingCustomMethod(s, "events/unsubscribe", func(ctx context.Context, ss *sdk.ServerSession, p *webhookParams) (*unsubscribeResult, error) {
		if err := checkEvents(ss, p); err != nil {
			return nil, err
		}
		if err := w.unsubscribe(ctx, p); err != nil {
			return nil, err
		}
		return &unsubscribeResult{ResultType: "complete"}, nil
	}); err != nil {
		panic(err)
	}
}

// Identify the principal through the same passive, authenticated read that
// validates the filter and cursor. Neither a client-provided ID nor the
// webhook signing secret is an authorization credential.
func (w *webhooks) lookup(ctx context.Context, p *webhookParams) (string, api.Request, api.Result, error) {
	q, err := p.request()
	if err != nil {
		return "", q, api.Result{}, err
	}
	if p.Delivery.URL != w.url || p.MaxEvents != nil {
		return "", q, api.Result{}, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected the configured webhook URL and no maxEvents"}
	}
	q.Limit = 1
	r, err := w.call(ctx, q)
	if err != nil {
		return "", q, r, eventError(err)
	}
	if r.Me == nil || r.Me.ID == "" {
		return "", q, r, &jsonrpc.Error{Code: -32024, Message: "Hive webhook requires an authenticated participant"}
	}
	// Equivalent filter orderings refresh the same subscription.
	filters := slices.Clone(q.LabelFilters)
	slices.Sort(filters)
	key, _ := json.Marshal(append([]string{r.Me.ID, w.url, p.Name, q.Channel}, slices.Compact(filters)...))
	sum := sha256.Sum256(key)
	return fmt.Sprintf("sub_%x", sum[:16]), q, r, nil
}

func (w *webhooks) subscribe(ctx context.Context, p *webhookParams) (*webhookResult, error) {
	encoded, ok := strings.CutPrefix(p.Delivery.Secret, "whsec_")
	if !ok || len(encoded) > 88 || p.Delivery.Mode != "webhook" || (p.TTL != nil && *p.TTL < 1) {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected webhook delivery, whsec_ secret and positive ttlMs"}
	}
	secret, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(secret) < 24 || len(secret) > 64 || strings.ContainsAny(encoded, "\r\n") {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected whsec_ and base64 of 24 to 64 bytes"}
	}
	started := time.Now()
	id, q, r, err := w.lookup(ctx, p)
	if err != nil {
		return nil, err
	}
	ttl := 5 * time.Minute
	if p.TTL != nil {
		ttl = time.Duration(max(1000, min(*p.TTL, ttl.Milliseconds()))) * time.Millisecond
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	h := w.live[id]
	if h != nil && !now.Before(h.expires) {
		w.stop(h)
		h = nil
	}
	initial := h == nil
	if initial {
		if len(w.live) >= 32 {
			return nil, &jsonrpc.Error{Code: -32025, Message: "Hive webhook subscription limit reached", Data: json.RawMessage(`{"limit":"subscriptions","max":32}`)}
		}
		// Never advance the response cursor beyond an undelivered replay.
		if len(r.Notifications) == 0 {
			q.After = r.Cursor
		}
		lifetime, cancel := context.WithCancel(w.ctx)
		h = &webhook{id: id, cancel: cancel, cursor: q.After}
		w.live[id] = h
		go w.run(lifetime, h, p.Name, q, r, started)
	} else {
		h.timer.Stop()
		if !bytes.Equal(h.secret, secret) {
			h.previous, h.rotated = h.secret, now
		}
	}
	h.secret = secret
	h.expires = now.Add(ttl)
	h.timer = time.AfterFunc(ttl, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !time.Now().Before(h.expires) {
			w.stop(h)
		}
	})
	return &webhookResult{ResultType: "complete", ID: id, Cursor: h.cursor, Truncated: initial && r.Truncated, RefreshBefore: h.expires.UTC()}, nil
}

// stop runs under mu and must not tear down a replacement subscription.
func (w *webhooks) stop(h *webhook) {
	if w.live[h.id] == h {
		delete(w.live, h.id)
		h.timer.Stop()
		h.cancel()
	}
}

func (w *webhooks) unsubscribe(ctx context.Context, p *webhookParams) error {
	id, _, _, err := w.lookup(ctx, p)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.live[id]
	if h == nil {
		return &jsonrpc.Error{Code: -32023, Message: "unknown Hive webhook subscription"}
	}
	w.stop(h)
	return nil
}

// One in-flight delivery per subscription keeps the watermark behind all
// pending retries. A successful POST never acknowledges a Hive notification.
func (w *webhooks) run(ctx context.Context, h *webhook, name string, q api.Request, r api.Result, started time.Time) {
	defer func() { w.mu.Lock(); defer w.mu.Unlock(); w.stop(h) }()
	for ctx.Err() == nil {
		if len(r.Notifications) > 0 {
			event := struct {
				occurrence
				Cursor string `json:"cursor"`
			}{toOccurrence(name, r.Notifications[0]), r.Cursor}
			w.deliver(ctx, h, "", event, func() bool {
				// Recheck access and visibility before retransmitting an event.
				retry := replayRequest(q, started)
				retry.TimeoutMS = 0
				next, err := w.call(ctx, retry)
				return err == nil && len(next.Notifications) > 0 && next.Notifications[0].ID == r.Notifications[0].ID
			})
		}
		w.mu.Lock()
		h.cursor = r.Cursor
		w.mu.Unlock()
		q.After = r.Cursor
		if !r.HasMore {
			q.MaxAgeMS = nil
		}
		q.TimeoutMS = 30000
		for {
			next, err := w.call(ctx, replayRequest(q, started))
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				r = next
				break
			}
			var rpc *jsonrpc.Error
			if errors.As(eventError(err), &rpc) && (rpc.Code == -32024 || rpc.Code == -32023 || rpc.Code == -32026 || rpc.Code == jsonrpc.CodeInvalidParams) {
				// Retire the subscription before notifying the endpoint. A
				// new subscribe may race the POST and must start a new worker.
				w.mu.Lock()
				if w.live[h.id] != h {
					w.mu.Unlock()
					return
				}
				w.stop(h)
				w.mu.Unlock()
				terminal, cancel := context.WithDeadline(w.ctx, h.expires)
				defer cancel()
				w.deliver(terminal, h, "terminated", map[string]any{"type": "terminated", "error": rpc}, nil)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		if r.Truncated {
			cursor := r.Cursor
			if len(r.Notifications) > 0 {
				cursor = q.After
			}
			w.deliver(ctx, h, "gap", map[string]string{"type": "gap", "cursor": cursor}, nil)
		}
	}
}

func (w *webhooks) deliver(ctx context.Context, h *webhook, kind string, payload any, visible func() bool) {
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if kind != "" {
		kind += "_"
	}
	id := "msg_" + kind + rand.Text()
	for attempt := 0; attempt < 4 && ctx.Err() == nil; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second << (attempt - 1)):
			}
			if visible != nil && !visible() {
				// Do not transmit on uncertain access. An upstream outage can
				// recover by the next bounded attempt.
				continue
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(body))
		if err != nil {
			return
		}
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		sign := func(key []byte) string {
			mac := hmac.New(sha256.New, key)
			mac.Write([]byte(id + "." + timestamp + "."))
			mac.Write(body)
			return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		w.mu.Lock()
		signature := sign(h.secret)
		if time.Since(h.rotated) < 30*time.Second {
			signature += " " + sign(h.previous)
		}
		w.mu.Unlock()
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("webhook-id", id)
		req.Header.Set("webhook-timestamp", timestamp)
		req.Header.Set("webhook-signature", signature)
		req.Header.Set("X-MCP-Subscription-Id", h.id)
		resp, err := w.client.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode/100 == 2 || resp.StatusCode == 410 || resp.StatusCode == 413 {
			return
		}
	}
}
