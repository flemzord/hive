package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/httpapi"
)

func TestBrowserTelemetryRecordsOnlyBoundedFields(t *testing.T) {
	mux := http.NewServeMux()
	type sample struct {
		operation, outcome string
		duration           time.Duration
	}
	var samples []sample
	httpapi.RegisterBrowserTelemetry(mux, func(r *http.Request) bool {
		return r.Header.Get("X-Fixture-Session") == "active"
	}, func(_ context.Context, operation, outcome string, duration time.Duration) {
		samples = append(samples, sample{operation, outcome, duration})
	})
	for _, tc := range []struct {
		name, body string
		allowed    bool
		status     int
	}{
		{"success", `{"operation":"open_thread","outcome":"success","duration_ms":42}`, true, 204},
		{"local error", `{"operation":"copy_timeline","outcome":"local_error","duration_ms":63}`, true, 204},
		{"anonymous", `{"operation":"open_thread","outcome":"success","duration_ms":12}`, false, 403},
		{"unknown operation", `{"operation":"fixture-resource","outcome":"success","duration_ms":12}`, true, 400},
		{"unknown outcome", `{"operation":"open_thread","outcome":"fixture-error","duration_ms":12}`, true, 400},
		{"extra field", `{"operation":"open_thread","outcome":"success","duration_ms":12,"payload":"synthetic"}`, true, 400},
		{"oversize", strings.Repeat("x", 513), true, 413},
		{"outside duration", `{"operation":"open_thread","outcome":"success","duration_ms":120001}`, true, 400},
		{"negative duration", `{"operation":"open_thread","outcome":"success","duration_ms":-1}`, true, 400},
		{"missing duration", `{"operation":"open_thread","outcome":"success"}`, true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/browser-telemetry", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			if tc.allowed {
				r.Header.Set("X-Fixture-Session", "active")
			}
			out := httptest.NewRecorder()
			mux.ServeHTTP(out, r)
			if out.Code != tc.status {
				t.Fatalf("got %d, want %d", out.Code, tc.status)
			}
			if out.Body.Len() != 0 {
				t.Fatal("collector response carried a body")
			}
		})
	}
	if len(samples) != 2 || samples[0] != (sample{"open_thread", "success", 42 * time.Millisecond}) ||
		samples[1] != (sample{"copy_timeline", "local_error", 63 * time.Millisecond}) {
		t.Fatalf("unexpected observations: %+v", samples)
	}
}
