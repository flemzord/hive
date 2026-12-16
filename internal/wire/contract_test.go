package wire_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/wire"
	"google.golang.org/protobuf/proto"
)

func TestRequest(t *testing.T) {
	retention := 0
	req := api.Request{Labels: map[string]string{"area": "web"}, IfLabels: map[string]string{"type": "bug"}, IfUnset: []string{"owner"}, Unset: []string{"status"}, LabelFilters: []string{"priority"}, MessageIDs: []string{"1", "9"}, EventKind: "mention", MaxAgeMS: new(int64), Op: "send", Channel: "c", Name: "Review 🐝", Private: true, Target: "u1", Role: "member", Text: "A", Metadata: json.RawMessage(`{"n":9007199254740993}`), ReplyTo: "t", Message: "m", Notification: "n", Level: "mentions", Status: "busy", RetentionDays: &retention, After: "1", Before: "3", Limit: 1, TimeoutMS: 2000, Mentions: true}
	encoded := wire.EncodeRequest(req)
	if !proto.Equal(encoded, proto.Clone(encoded)) {
		t.Fatal("cannot clone request")
	}
	if got := wire.DecodeRequest(encoded); !reflect.DeepEqual(got, req) {
		t.Fatalf("request changed: %#v", got)
	}
	if got := wire.DecodeRequest(wire.EncodeRequest(api.Request{})); got.RetentionDays != nil {
		t.Fatal("missing override should inherit")
	}
}

func TestResult(t *testing.T) {
	p := api.Participant{ID: "u", Name: "Alice", Handle: "alice", OwnerID: "v", Tool: "claude", Role: "agent", Presence: "online", Status: "available", Detail: "hot", LastSeen: "2026-01-01T10:00:00Z"}
	days := 7
	c := api.Channel{ID: "c", Name: "general", Kind: "public", Members: []string{"u"}, Listening: []string{"u"}, Admins: []string{"v"}, Archived: true, Level: "all", RetentionDays: &days, ReadUntil: "7", Unread: 2}
	m := api.Message{Labels: map[string]string{"area": "web"}, ID: "12", ChannelID: "c", AuthorID: "u", ReplyTo: "10", Quote: &api.Quote{AuthorID: "u2", Text: "Hey"}, Text: "Hello", Metadata: json.RawMessage(`{"id":12345}`), CreatedAt: p.LastSeen}
	res := api.Result{LabelHistory: []api.LabelChange{{ID: "3", ActorID: "u", Key: "area", Before: "cli", After: "web", CreatedAt: p.LastSeen}}, Cursor: "example", HasMore: true, Truncated: true, Me: &p, Participants: []api.Participant{p}, Channels: []api.Channel{c}, Channel: &c, Messages: []api.Message{m}, Message: &m, Notifications: []api.Notification{{ID: "3", Kind: "mention", Message: m}}, RetentionDays: 42, TimedOut: true}
	encoded := wire.EncodeResult(res)
	data, err := proto.Marshal(encoded)
	if err != nil {
		t.Fatal(err)
	}
	decoded := wire.EncodeResult(api.Result{})
	if err = proto.Unmarshal(data, decoded); err != nil {
		t.Fatal(err)
	}
	if got := wire.DecodeResult(decoded); !reflect.DeepEqual(got, res) {
		t.Fatalf("reply changed: %#v", got)
	}
}

func TestLabelRequestsRequireCapableServer(t *testing.T) {
	for _, q := range []api.Request{
		{Op: "send", Labels: map[string]string{"type": "bug"}},
		{Op: "read", LabelFilters: []string{"type=bug"}},
	} {
		f := wire.EncodeRequest(q)
		if f.Op == q.Op || !reflect.DeepEqual(wire.DecodeRequest(f), q) {
			t.Fatalf("unsafe downgrade for %v", q)
		}
	}
}
