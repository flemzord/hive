package incidenthook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
)

const sampleIncident = `{"visibility":"public","name":"API down","reference":"INC-42","id":"abc","incident_status":{"name":"Investigating","category":"live"},"severity":{"name":"Critical"},"team_ids":["ABC"],"custom_field_entries":[{"custom_field":{"name":"Services"},"values":[{"value_catalog_entry":{"name":"Billing"}}]}],"summary":"do not persist"}`
const sampleAlert = `{"title":"Latency","id":"alert1","attributes":[{"attribute":{"name":"Team"},"value":{"literal":"Platform"}},{"attribute":{"name":"Service"},"array_value":[{"catalog_entry":{"name":"API"}}]}]}`

func envelope(event, data string) string {
	return fmt.Sprintf(`{"event_type":%q,%q:%s}`, event, event, data)
}

func TestMessage(t *testing.T) {
	change := func(from, to string) string {
		return fmt.Sprintf(`{"incident":%s,"new_status":{"category":%q},"previous_status":{"category":%q}}`, sampleIncident, to, from)
	}
	for _, tc := range []struct{ event, data, action, status string }{
		{"public_alert.alert_created_v1", sampleAlert, "firing", "firing"},
		{"public_alert.alert_resolved_v1", sampleAlert, "resolved", "resolved"},
		{"public_incident.incident_created_v2", sampleIncident, "created", "investigating"},
		{"public_incident.incident_updated_v2", sampleIncident, "updated", "investigating"},
		{"public_incident.incident_status_updated_v2", change("triage", "live"), "status_changed", "live"},
		{"public_incident.incident_status_updated_v2", change("live", "learning"), "resolved", "learning"},
		{"public_incident.incident_status_updated_v2", change("live", "closed"), "resolved", "closed"},
		{"public_incident.incident_status_updated_v2", change("learning", "closed"), "status_changed", "closed"},
	} {
		r, err := message([]byte(envelope(tc.event, tc.data)), "msg_1")
		l := r.Labels
		if err != nil || l["source"] != "incidentio" || l["action"] != tc.action || l["status"] != tc.status || strings.Contains(string(r.Metadata), "do not persist") {
			t.Fatal(tc.event, r, err)
		}
		if strings.HasPrefix(tc.event, "public_alert") {
			if l["team"] != "platform" || l["service"] != "api" || l["type"] != "alert" {
				t.Fatal(l)
			}
		} else if l["team"] != "abc" || l["service"] != "billing" || l["severity"] != "critical" || l["type"] != "incident" {
			t.Fatal(l)
		}
	}
}

func TestReceiver(t *testing.T) {
	key := []byte("test-secret")
	routes := []Route{{"one", []string{"incident.created"}}, {"two", []string{"incident.created"}}}
	calls := 0
	h := New(key, routes, func(_ context.Context, id, digest string, r api.Request) (bool, error) {
		calls++
		if id != "msg_1" || len(digest) != 64 || r.Channel != "one" {
			t.Fatal(id, digest, r)
		}
		return true, nil
	})
	const event = "public_incident.incident_created_v2"
	body := envelope(event, sampleIncident)
	for _, tc := range []struct {
		body, prefix string
		offset       int64
		want         int
	}{
		{body, "webhook", 0, 201}, {body, "svix", 0, 201}, {body, "webhook", -301, 401}, {body, "webhook", 310, 401}, {body, "invalid", 0, 401},
		{envelope("private_incident.incident_created_v2", sampleIncident), "webhook", 0, 204},
		{envelope("private_alert.alert_created_v1", sampleAlert), "webhook", 0, 204},
		{envelope(event, strings.Replace(sampleIncident, "public", "private", 1)), "webhook", 0, 204},
		{envelope(event, `{"id":"abc"}`), "webhook", 0, 204},
		{envelope("public_alert.alert_created_v1", sampleAlert), "webhook", 0, 204},
		{"{", "webhook", 0, 400}, {strings.Repeat("x", 1<<20+1), "webhook", 0, 413},
	} {
		ts := fmt.Sprint(time.Now().Unix() + tc.offset)
		mac := hmac.New(sha256.New, key)
		fmt.Fprintf(mac, "msg_1.%s.%s", ts, tc.body)
		req := httptest.NewRequest("POST", "/webhooks/incidentio", nil)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(tc.prefix+"-id", "msg_1")
		req.Header.Set(tc.prefix+"-timestamp", ts)
		req.Header.Set(tc.prefix+"-signature", "v1,invalid v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		check := func(payload string, want int) {
			req.Body = io.NopCloser(strings.NewReader(payload))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("got %d want %d", w.Code, want)
			}
		}
		check(tc.body, tc.want)
		if tc.want == 201 {
			check(tc.body+" ", 401)
			req.Header.Set(tc.prefix+"-id", "msg_2")
			check(tc.body, 401)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}
