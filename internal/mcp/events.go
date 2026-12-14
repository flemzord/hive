package mcp

import (
	"context"
	"errors"

	"github.com/flemzord/hive/internal/api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const eventsExtension = "io.modelcontextprotocol/events"

// Each notification has exactly one reason, assigned by hived at send time.
var eventTypes = []struct{ name, kind, description string }{
	{"hive.mention", "mention", "A direct or group mention matched this participant."},
	{"hive.direct_message", "dm", "A direct message triggered a notification."},
	{"hive.thread_reply", "reply", "A reply triggered a notification in a thread you participated in."},
	{"hive.channel_message", "message", "A message triggered a notification under the all preference."},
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

func listEvents(_ context.Context, ss *sdk.ServerSession, p *sdk.ListResourcesParams) (*listEventsResult, error) {
	if err := checkEvents(ss, p); err != nil {
		return nil, err
	}
	if p.Cursor != "" {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "invalid events list cursor"}
	}
	out := &listEventsResult{ResultType: "complete"}
	required := []string{"notificationId", "messageId", "channelId", "authorId"}
	properties := map[string]any{"threadId": map[string]string{"type": "string"}}
	for _, key := range required {
		properties[key] = map[string]string{"type": "string"}
	}
	for _, e := range eventTypes {
		out.Events = append(out.Events, eventDescriptor{
			Name: e.name, Description: e.description, Delivery: []string{"poll"},
			InputSchema:   map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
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
	if len(p.Arguments) > 0 || (p.Cursor != nil && *p.Cursor == "") || (p.MaxEvents != nil && *p.MaxEvents < 1) || (p.MaxAgeMS != nil && *p.MaxAgeMS < 0) {
		return q, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "expected no filters, a nonempty cursor or null, positive maxEvents and nonnegative maxAgeMs"}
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

func registerEvents(s *sdk.Server, call callFunc) {
	if err := sdk.AddReceivingCustomMethod(s, "events/list", listEvents); err != nil {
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
		r, err := call(ctx, q)
		if err != nil {
			var failure *api.Error
			if errors.As(err, &failure) {
				switch failure.Code {
				case "forbidden", "unauthenticated", "conflict":
					return nil, &jsonrpc.Error{Code: -32024, Message: "Hive event access denied"}
				case "invalid":
					if failure.Message == "unknown operation" {
						return nil, &jsonrpc.Error{Code: -32026, Message: "update hived to enable MCP Events"}
					}
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: failure.Message}
				}
			}
			return nil, err
		}
		out := &pollResult{
			ResultType: "complete", Events: make([]occurrence, 0, len(r.Notifications)),
			Cursor: r.Cursor, HasMore: r.HasMore, Truncated: r.Truncated, NextPollMS: 15000,
		}
		for _, n := range r.Notifications {
			m := n.Message
			data := map[string]string{"notificationId": n.ID, "messageId": m.ID, "channelId": m.ChannelID, "authorId": m.AuthorID}
			if m.Thread != "" {
				data["threadId"] = m.Thread
			}
			out.Events = append(out.Events, occurrence{EventID: n.ID, Name: p.Name, Timestamp: m.CreatedAt, Data: data})
		}
		return out, nil
	}); err != nil {
		panic(err)
	}
}
