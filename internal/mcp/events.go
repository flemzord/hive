package mcp

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const eventsExtension = "io.modelcontextprotocol/events"

// Label transitions are independent of the three inbox notification reasons.
var eventTypes = []struct{ name, kind, description string }{
	{"hive.mention", "mention", "A direct or group mention matched this participant."},
	{"hive.thread_reply", "reply", "A reply triggered a notification in a thread you participated in."},
	{"hive.channel_message", "message", "A message triggered a notification under the all preference."},
	{"hive.label_match", "label_match", "A new thread matches or an existing thread enters the filter. Excludes your own changes. Read the root by messageId and verify current labels before acting. No inbox acknowledgment."},
}

type listEventsResult struct {
	sdk.ResultBase
	ResultType string            `json:"resultType"`
	Events     []eventDescriptor `json:"events"`
}

type eventDescriptor struct {
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Delivery      []string       `json:"delivery"`
	InputSchema   map[string]any `json:"inputSchema"`
	PayloadSchema map[string]any `json:"payloadSchema"`
}

type pollParams struct {
	sdk.ParamsBase
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Cursor    *string        `json:"cursor"`
	MaxAgeMS  *int64         `json:"maxAgeMs,omitempty"`
	MaxEvents *int64         `json:"maxEvents,omitempty"`
}

type occurrence struct {
	EventID   string            `json:"eventId"`
	Name      string            `json:"name"`
	Timestamp string            `json:"timestamp"`
	Data      map[string]string `json:"data"`
}

type pollResult struct {
	sdk.ResultBase
	ResultType string       `json:"resultType"`
	Events     []occurrence `json:"events"`
	Cursor     string       `json:"cursor"`
	HasMore    bool         `json:"hasMore"`
	Truncated  bool         `json:"truncated"`
	NextPollMS int          `json:"nextPollMs"`
}

func checkEvents(ss *sdk.ServerSession, p sdk.Params) error {
	req := sdk.ServerRequest[sdk.Params]{Session: ss, Params: p}
	if !sdk.HasParams(&req) {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "missing event request parameters"}
	}
	caps := req.ClientCapabilities()
	if req.ProtocolVersion() >= "2026-07-28" && caps != nil {
		if _, ok := caps.Extensions[eventsExtension].(map[string]any); ok {
			return nil
		}
	}
	return &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "MCP Events requires protocol 2026-07-28 and client opt-in"}
}

func listEvents(delivery []string, ss *sdk.ServerSession, p *sdk.ListResourcesParams) (*listEventsResult, error) {
	if err := checkEvents(ss, p); err != nil {
		return nil, err
	}
	if p.Cursor != "" {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "invalid events list cursor"}
	}
	out := &listEventsResult{ResultType: "complete"}
	for _, e := range eventTypes {
		input := map[string]any{
			"type": "object", "additionalProperties": false,
			"properties": map[string]any{
				"channelId": map[string]string{"type": "string", "description": "Exact Hive channel ID. Omit for all channels."},
			},
		}
		required := []string{"notificationId", "messageId", "channelId", "authorId"}
		properties := map[string]any{"threadId": map[string]string{"type": "string"}}
		if e.kind == "label_match" {
			input["required"] = []string{"channelId", "labelFilters"}
			input["properties"] = map[string]any{
				"channelId": map[string]string{"type": "string", "description": "Exact Hive channel ID."},
				"labelFilters": map[string]any{
					"type": "array", "minItems": 1, "maxItems": 16, "items": map[string]any{"type": "string", "minLength": 1},
					"description": "Match a key or key=value. Different keys must all match. Values for one key are alternatives.",
				},
			}
			required = []string{"messageId", "channelId"}
			properties = map[string]any{}
		}
		for _, key := range required {
			properties[key] = map[string]string{"type": "string"}
		}
		out.Events = append(out.Events, eventDescriptor{
			Name: e.name, Description: e.description, Delivery: delivery,
			InputSchema:   input,
			PayloadSchema: map[string]any{"type": "object", "properties": properties, "required": required},
		})
	}
	return out, nil
}

func (p *pollParams) request() (api.Request, error) {
	q := api.Request{Op: "events"}
	if p.Name == "" {
		return q, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "missing event name"}
	}
	for _, e := range eventTypes {
		if e.name == p.Name {
			q.EventKind = e.kind
			break
		}
	}
	if q.EventKind == "" {
		return q, &jsonrpc.Error{Code: -32023, Message: "unknown Hive event"}
	}
	if q.EventKind == "label_match" {
		channel, ok := p.Arguments["channelId"].(string)
		filters, _ := p.Arguments["labelFilters"].([]any)
		if !ok || channel == "" || strings.TrimSpace(channel) != channel || len(p.Arguments) != 2 || len(filters) < 1 || len(filters) > 16 {
			return q, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected channelId and 1 to 16 labelFilters"}
		}
		q.Channel = channel
		for _, raw := range filters {
			filter, ok := raw.(string)
			if !ok || filter == "" {
				return q, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected a nonempty label filter string"}
			}
			q.LabelFilters = append(q.LabelFilters, filter)
		}
	} else if len(p.Arguments) > 0 {
		channel, ok := p.Arguments["channelId"].(string)
		if !ok || len(p.Arguments) != 1 || channel == "" || strings.TrimSpace(channel) != channel {
			return q, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected an optional channelId string"}
		}
		q.Channel = channel
	}
	if (p.Cursor != nil && *p.Cursor == "") || (p.MaxEvents != nil && *p.MaxEvents < 1) || (p.MaxAgeMS != nil && *p.MaxAgeMS < 0) {
		return q, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected a nonempty cursor or null, positive maxEvents and nonnegative maxAgeMs"}
	}
	if p.Cursor != nil {
		q.After = *p.Cursor
		q.MaxAgeMS = p.MaxAgeMS
	}
	if p.MaxEvents != nil {
		q.Limit = int(min(*p.MaxEvents, 500))
	}
	return q, nil
}

func eventError(err error) error {
	var failure *api.Error
	if errors.As(err, &failure) {
		switch failure.Code {
		case "forbidden", "unauthenticated", "conflict":
			return &jsonrpc.Error{Code: -32024, Message: "Hive event access denied"}
		case "invalid":
			if failure.Message == "unknown operation" {
				return &jsonrpc.Error{Code: -32026, Message: "update hived to enable MCP Events"}
			}
			return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: failure.Message}
		}
	}
	return err
}

func toOccurrence(name string, n api.Notification) occurrence {
	m := n.Message
	if name == "hive.label_match" {
		// The transition journal and the inbox use separate numeric sequences.
		return occurrence{EventID: "label_match:" + n.ID, Name: name, Timestamp: m.CreatedAt,
			Data: map[string]string{"messageId": m.ID, "channelId": m.ChannelID}}
	}
	data := map[string]string{"notificationId": n.ID, "messageId": m.ID, "channelId": m.ChannelID, "authorId": m.AuthorID}
	if m.Thread != "" {
		data["threadId"] = m.Thread
	}
	return occurrence{EventID: n.ID, Name: name, Timestamp: m.CreatedAt, Data: data}
}

// Earlier hived builds ignored channel and timeout fields and omitted Me.
// Never report an unfiltered page as filtered or loop against those builds.
func eventCalls(call callFunc) callFunc {
	return func(ctx context.Context, q api.Request) (api.Result, error) {
		r, err := call(ctx, q)
		if err == nil && !r.TimedOut && (r.Me == nil || r.Me.ID == "") {
			return api.Result{}, &jsonrpc.Error{Code: -32026, Message: "update hived to enable event streaming and filtering"}
		}
		if err == nil && q.EventKind == "label_match" {
			for _, n := range r.Notifications {
				eventID, eventErr := strconv.ParseUint(n.ID, 10, 63)
				rootID, rootErr := strconv.ParseUint(n.Message.ID, 10, 63)
				if eventErr != nil || rootErr != nil || eventID == 0 || rootID == 0 || n.Kind != q.EventKind || n.Message.ChannelID != q.Channel || n.Message.Thread != "" {
					return api.Result{}, &jsonrpc.Error{Code: -32026, Message: "unexpected Hive label event scope"}
				}
			}
		}
		return r, err
	}
}

func registerEvents(s *sdk.Server, call callFunc, delivery []string) {
	if err := sdk.AddReceivingCustomMethod(s, "events/list", func(_ context.Context, ss *sdk.ServerSession, p *sdk.ListResourcesParams) (*listEventsResult, error) {
		return listEvents(delivery, ss, p)
	}); err != nil {
		panic(err)
	}
	if err := sdk.AddReceivingCustomMethod(s, "events/poll", func(ctx context.Context, ss *sdk.ServerSession, p *pollParams) (*pollResult, error) {
		if err := checkEvents(ss, p); err != nil {
			return nil, err
		}
		q, err := p.request()
		if err != nil {
			return nil, err
		}
		fetch := call
		if q.Channel != "" {
			fetch = eventCalls(call)
		}
		r, err := fetch(ctx, q)
		if err != nil {
			return nil, eventError(err)
		}
		out := &pollResult{
			ResultType: "complete", Events: make([]occurrence, 0, len(r.Notifications)),
			Cursor: r.Cursor, HasMore: r.HasMore, Truncated: r.Truncated, NextPollMS: 15000,
		}
		for _, n := range r.Notifications {
			out.Events = append(out.Events, toOccurrence(p.Name, n))
		}
		return out, nil
	}); err != nil {
		panic(err)
	}
}

// Keep the replay cutoff fixed across pages and retries. hived accepts a
// relative age, so compensate for time spent delivering earlier occurrences.
func replayRequest(q api.Request, started time.Time) api.Request {
	if q.MaxAgeMS != nil {
		elapsed := time.Since(started).Milliseconds()
		age := min(*q.MaxAgeMS, math.MaxInt64-elapsed) + elapsed
		q.MaxAgeMS = &age
	}
	return q
}
