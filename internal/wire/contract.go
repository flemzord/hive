// Package wire converts the public Protobuf contract to the application types.
// Keep bytes and optional fields intact without a JSON round trip.
package wire

import (
	"github.com/flemzord/hive/internal/api"
	pb "github.com/flemzord/hive/proto/hive/v1"
)

func days[T, U int | int64](p *U) *T {
	if p == nil {
		return nil
	}
	n := T(*p)
	return &n
}

func EncodeRequest(q api.Request) *pb.Request {
	return &pb.Request{
		EventKind: q.EventKind, MaxAgeMs: q.MaxAgeMS, MessageIds: q.MessageIDs,
		Op: q.Op, Channel: q.Channel, Name: q.Name, Private: q.Private,
		Target: q.Target, Role: q.Role, Text: q.Text,
		Metadata: q.Metadata, Thread: q.Thread, Message: q.Message, Notification: q.Notification,
		Level: q.Level, Status: q.Status, RetentionDays: days[int64](q.RetentionDays),
		After: q.After, Before: q.Before, Limit: int64(q.Limit), TimeoutMs: int64(q.TimeoutMS), Mentions: q.Mentions,
	}
}

func DecodeRequest(q *pb.Request) api.Request {
	return api.Request{
		EventKind: q.EventKind, MaxAgeMS: q.MaxAgeMs, MessageIDs: q.MessageIds,
		Op: q.Op, Channel: q.Channel, Name: q.Name, Private: q.Private,
		Target: q.Target, Role: q.Role, Text: q.Text,
		Metadata: q.Metadata, Thread: q.Thread, Message: q.Message, Notification: q.Notification,
		Level: q.Level, Status: q.Status, RetentionDays: days[int](q.RetentionDays),
		After: q.After, Before: q.Before, Limit: int(q.Limit), TimeoutMS: int(q.TimeoutMs), Mentions: q.Mentions,
	}
}

func encodeParticipant(p api.Participant) *pb.Participant {
	return &pb.Participant{Id: p.ID, Name: p.Name, Handle: p.Handle, OwnerId: p.OwnerID, Tool: p.Tool,
		Role: p.Role, Presence: p.Presence, Status: p.Status, Detail: p.Detail, LastSeen: p.LastSeen}
}

func decodeParticipant(p *pb.Participant) api.Participant {
	return api.Participant{ID: p.Id, Name: p.Name, Handle: p.Handle, OwnerID: p.OwnerId, Tool: p.Tool,
		Role: p.Role, Presence: p.Presence, Status: p.Status, Detail: p.Detail, LastSeen: p.LastSeen}
}

func encodeChannel(c api.Channel) *pb.Channel {
	return &pb.Channel{Id: c.ID, Name: c.Name, Kind: c.Kind, Members: c.Members, Listening: c.Listening, Admins: c.Admins,
		Archived: c.Archived, Level: c.Level, RetentionDays: days[int64](c.RetentionDays), ReadUntil: c.ReadUntil, Unread: int64(c.Unread)}
}

func decodeChannel(c *pb.Channel) api.Channel {
	return api.Channel{ID: c.Id, Name: c.Name, Kind: c.Kind, Members: c.Members, Listening: c.Listening, Admins: c.Admins,
		Archived: c.Archived, Level: c.Level, RetentionDays: days[int](c.RetentionDays), ReadUntil: c.ReadUntil, Unread: int(c.Unread)}
}

func encodeMessage(m api.Message) *pb.Message {
	return &pb.Message{Id: m.ID, ChannelId: m.ChannelID, AuthorId: m.AuthorID, Thread: m.Thread, Text: m.Text, Metadata: m.Metadata, CreatedAt: m.CreatedAt}
}

func decodeMessage(m *pb.Message) api.Message {
	return api.Message{ID: m.GetId(), ChannelID: m.GetChannelId(), AuthorID: m.GetAuthorId(), Thread: m.GetThread(), Text: m.GetText(), Metadata: m.GetMetadata(), CreatedAt: m.GetCreatedAt()}
}

func EncodeResult(r api.Result) *pb.Result {
	out := &pb.Result{Cursor: r.Cursor, HasMore: r.HasMore, Truncated: r.Truncated, TimedOut: r.TimedOut, RetentionDays: int64(r.RetentionDays)}
	if r.Me != nil {
		out.Me = encodeParticipant(*r.Me)
	}
	if r.Channel != nil {
		out.Channel = encodeChannel(*r.Channel)
	}
	if r.Message != nil {
		out.Message = encodeMessage(*r.Message)
	}
	for _, p := range r.Participants {
		out.Participants = append(out.Participants, encodeParticipant(p))
	}
	for _, c := range r.Channels {
		out.Channels = append(out.Channels, encodeChannel(c))
	}
	for _, m := range r.Messages {
		out.Messages = append(out.Messages, encodeMessage(m))
	}
	for _, n := range r.Notifications {
		out.Notifications = append(out.Notifications, &pb.Notification{Id: n.ID, Kind: n.Kind, Message: encodeMessage(n.Message)})
	}
	return out
}

func DecodeResult(r *pb.Result) api.Result {
	out := api.Result{Cursor: r.Cursor, HasMore: r.HasMore, Truncated: r.Truncated, TimedOut: r.TimedOut, RetentionDays: int(r.RetentionDays)}
	if r.Me != nil {
		p := decodeParticipant(r.Me)
		out.Me = &p
	}
	if r.Channel != nil {
		c := decodeChannel(r.Channel)
		out.Channel = &c
	}
	if r.Message != nil {
		m := decodeMessage(r.Message)
		out.Message = &m
	}
	for _, p := range r.Participants {
		out.Participants = append(out.Participants, decodeParticipant(p))
	}
	for _, c := range r.Channels {
		out.Channels = append(out.Channels, decodeChannel(c))
	}
	for _, m := range r.Messages {
		out.Messages = append(out.Messages, decodeMessage(m))
	}
	for _, n := range r.Notifications {
		out.Notifications = append(out.Notifications, api.Notification{ID: n.Id, Kind: n.Kind, Message: decodeMessage(n.Message)})
	}
	return out
}
