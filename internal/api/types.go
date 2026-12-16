// Package api defines Hive's versioned application contract, shared by all clients.
package api

import "encoding/json"

// Identity is supplied by the authenticated transport. Only Session is client input.
type Identity struct {
	Login   string
	Handle  string
	Name    string
	Session Session
}

type Session struct {
	ID   string `json:"id,omitempty"`
	Tool string `json:"tool,omitempty"`
	Name string `json:"name,omitempty"`
}

type Request struct {
	Labels        map[string]string `json:"labels,omitempty"`
	LabelFilters  []string          `json:"label_filters,omitempty"`
	Unset         []string          `json:"unset,omitempty"`
	IfLabels      map[string]string `json:"if_labels,omitempty"`
	IfUnset       []string          `json:"if_unset,omitempty"`
	EventKind     string            `json:"event_kind,omitempty"`
	MaxAgeMS      *int64            `json:"max_age_ms,omitempty"`
	Op            string            `json:"op"`
	Channel       string            `json:"channel,omitempty"`
	Name          string            `json:"name,omitempty"`
	Private       bool              `json:"private,omitempty"`
	Target        string            `json:"target,omitempty"`
	Role          string            `json:"role,omitempty"`
	Text          string            `json:"text,omitempty"`
	Metadata      json.RawMessage   `json:"metadata,omitempty"`
	ReplyTo       string            `json:"reply_to,omitempty"`
	Message       string            `json:"message,omitempty"`
	MessageIDs    []string          `json:"message_ids,omitempty"`
	Notification  string            `json:"notification,omitempty"`
	Level         string            `json:"level,omitempty"`
	Status        string            `json:"status,omitempty"`
	RetentionDays *int              `json:"retention_days,omitempty"`
	After         string            `json:"after,omitempty"`
	Before        string            `json:"before,omitempty"`
	Limit         int               `json:"limit,omitempty"`
	TimeoutMS     int               `json:"timeout_ms,omitempty"`
	Mentions      bool              `json:"mentions,omitempty"`
}

type LabelChange struct {
	ID        string `json:"id"`
	ActorID   string `json:"actor_id"`
	Key       string `json:"key"`
	Before    string `json:"before,omitempty"`
	After     string `json:"after,omitempty"`
	CreatedAt string `json:"created_at"`
}

type Result struct {
	LabelHistory  []LabelChange  `json:"label_history,omitempty"`
	Cursor        string         `json:"cursor,omitempty"`
	HasMore       bool           `json:"has_more,omitempty"`
	Truncated     bool           `json:"truncated,omitempty"`
	Me            *Participant   `json:"me,omitempty"`
	Participants  []Participant  `json:"participants,omitempty"`
	Channels      []Channel      `json:"channels,omitempty"`
	Channel       *Channel       `json:"channel,omitempty"`
	Messages      []Message      `json:"messages,omitempty"`
	Message       *Message       `json:"message,omitempty"`
	Notifications []Notification `json:"notifications,omitempty"`
	RetentionDays int            `json:"retention_days"`
	TimedOut      bool           `json:"timed_out,omitempty"`
}

type Participant struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Handle   string `json:"handle"`
	OwnerID  string `json:"owner_id,omitempty"`
	Tool     string `json:"tool,omitempty"`
	Role     string `json:"role"`
	Presence string `json:"presence"`
	Status   string `json:"status,omitempty"`
	Detail   string `json:"detail,omitempty"`
	LastSeen string `json:"last_seen"`
}

type LabelListener struct {
	ParticipantID string   `json:"participant_id"`
	LabelFilters  []string `json:"label_filters"`
}

type Channel struct {
	LabelListeners []LabelListener `json:"label_listeners,omitempty"`
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	Members        []string        `json:"members,omitempty"`
	Listening      []string        `json:"listening,omitempty"`
	Admins         []string        `json:"admins,omitempty"`
	Archived       bool            `json:"archived,omitempty"`
	Level          string          `json:"level,omitempty"`
	RetentionDays  *int            `json:"retention_days,omitempty"`
	ReadUntil      string          `json:"read_until,omitempty"`
	Unread         int             `json:"unread"`
}

type Quote struct {
	AuthorID string `json:"author_id"`
	Text     string `json:"text"`
}

type Message struct {
	Quote     *Quote            `json:"quote,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	ID        string            `json:"id"`
	ChannelID string            `json:"channel_id"`
	AuthorID  string            `json:"author_id"`
	ReplyTo   string            `json:"reply_to,omitempty"`
	Text      string            `json:"text"`
	Metadata  json.RawMessage   `json:"metadata,omitempty"`
	CreatedAt string            `json:"created_at"`
}

type Notification struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Message Message `json:"message"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Waits reports whether a request may block until a notification arrives.
// An events request without a cursor establishes a baseline immediately.
func (q Request) Waits() bool {
	return q.Op == "wait" || (q.Op == "events" && q.TimeoutMS != 0 && q.After != "")
}
