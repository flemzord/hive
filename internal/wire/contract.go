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
	// Older servers ignore unknown protobuf fields. Use distinct operations
	// so they cannot silently publish an unlabeled root or ignore a filter.
	if q.Op == "send" && len(q.Labels) > 0 {
		q.Op = "send_labeled"
	}
	if q.Op == "read" && len(q.LabelFilters) > 0 {
		q.Op = "read_labeled"
	}
	return &pb.Request{Op: q.Op,
		EventKind: q.EventKind, MaxAgeMs: q.MaxAgeMS, MessageIds: q.MessageIDs,
		Labels: q.Labels, LabelFilters: q.LabelFilters, Unset: q.Unset, IfLabels: q.IfLabels, IfUnset: q.IfUnset,
		Channel: q.Channel, Name: q.Name, Private: q.Private,
		Target: q.Target, Role: q.Role, Text: q.Text,
		Metadata: q.Metadata, ReplyTo: q.ReplyTo, Message: q.Message, Notification: q.Notification,
		Level: q.Level, Status: q.Status, RetentionDays: days[int64](q.RetentionDays),
		After: q.After, Before: q.Before, Limit: int64(q.Limit), TimeoutMs: int64(q.TimeoutMS), Mentions: q.Mentions,
	}
}

func DecodeRequest(q *pb.Request) api.Request {
	op := q.Op
	if op == "send_labeled" && len(q.Labels) > 0 {
		op = "send"
	}
	if op == "read_labeled" && len(q.LabelFilters) > 0 {
		op = "read"
	}
	return api.Request{
		Op:        op,
		EventKind: q.EventKind, MaxAgeMS: q.MaxAgeMs, MessageIDs: q.MessageIds,
		Labels: q.Labels, LabelFilters: q.LabelFilters, Unset: q.Unset, IfLabels: q.IfLabels, IfUnset: q.IfUnset,
		Channel: q.Channel, Name: q.Name, Private: q.Private,
		Target: q.Target, Role: q.Role, Text: q.Text,
		Metadata: q.Metadata, ReplyTo: q.ReplyTo, Message: q.Message, Notification: q.Notification,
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
	var listeners []*pb.LabelListener
	for _, l := range c.LabelListeners {
		listeners = append(listeners, &pb.LabelListener{ParticipantId: l.ParticipantID, LabelFilters: l.LabelFilters})
	}
	return &pb.Channel{LabelListeners: listeners, Id: c.ID, Name: c.Name, Kind: c.Kind, Members: c.Members, Listening: c.Listening, Admins: c.Admins,
		Archived: c.Archived, Level: c.Level, RetentionDays: days[int64](c.RetentionDays), ReadUntil: c.ReadUntil, Unread: int64(c.Unread)}
}

func decodeChannel(c *pb.Channel) api.Channel {
	var listeners []api.LabelListener
	for _, l := range c.LabelListeners {
		listeners = append(listeners, api.LabelListener{ParticipantID: l.GetParticipantId(), LabelFilters: l.GetLabelFilters()})
	}
	return api.Channel{LabelListeners: listeners, ID: c.Id, Name: c.Name, Kind: c.Kind, Members: c.Members, Listening: c.Listening, Admins: c.Admins,
		Archived: c.Archived, Level: c.Level, RetentionDays: days[int](c.RetentionDays), ReadUntil: c.ReadUntil, Unread: int(c.Unread)}
}

func encodeMessage(m api.Message) *pb.Message {
	var quote *pb.Quote
	if m.Quote != nil {
		quote = &pb.Quote{AuthorId: m.Quote.AuthorID, Text: m.Quote.Text}
	}
	return &pb.Message{Quote: quote, Labels: m.Labels, Id: m.ID, ChannelId: m.ChannelID, AuthorId: m.AuthorID, ReplyTo: m.ReplyTo, Text: m.Text, Metadata: m.Metadata, CreatedAt: m.CreatedAt}
}

func decodeMessage(m *pb.Message) api.Message {
	var quote *api.Quote
	if q := m.GetQuote(); q != nil {
		quote = &api.Quote{AuthorID: q.AuthorId, Text: q.Text}
	}
	return api.Message{Quote: quote, Labels: m.GetLabels(), ID: m.GetId(), ChannelID: m.GetChannelId(), AuthorID: m.GetAuthorId(), ReplyTo: m.GetReplyTo(), Text: m.GetText(), Metadata: m.GetMetadata(), CreatedAt: m.GetCreatedAt()}
}

func EncodeResult(r api.Result) *pb.Result {
	out := &pb.Result{Cursor: r.Cursor, HasMore: r.HasMore, Truncated: r.Truncated, TimedOut: r.TimedOut, RetentionDays: int64(r.RetentionDays)}
	for _, v := range r.LabelHistory {
		out.LabelHistory = append(out.LabelHistory, &pb.LabelChange{Id: v.ID, ActorId: v.ActorID, Key: v.Key, Before: v.Before, After: v.After, CreatedAt: v.CreatedAt})
	}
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
	for _, v := range r.LabelHistory {
		out.LabelHistory = append(out.LabelHistory, api.LabelChange{ID: v.Id, ActorID: v.ActorId, Key: v.Key, Before: v.Before, After: v.After, CreatedAt: v.CreatedAt})
	}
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
