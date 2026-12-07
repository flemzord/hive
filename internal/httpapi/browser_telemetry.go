package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"
)

func RegisterBrowserTelemetry(mux *http.ServeMux, authorize func(*http.Request) bool,
	record func(context.Context, string, string, time.Duration)) {
	mux.HandleFunc("POST /v1/browser-telemetry", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !authorize(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512))
		if err != nil {
			writeBrowserTelemetryError(w, err)
			return
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		var event struct {
			Operation string `json:"operation"`
			Outcome   string `json:"outcome"`
			Duration  *int64 `json:"duration_ms"`
		}
		if err := decoder.Decode(&event); err != nil {
			writeBrowserTelemetryError(w, err)
			return
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			writeBrowserTelemetryError(w, err)
			return
		}
		if !browserOperation(event.Operation) || !browserOutcome(event.Outcome) ||
			event.Duration == nil || *event.Duration < 0 || *event.Duration > 120_000 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		record(r.Context(), event.Operation, event.Outcome, time.Duration(*event.Duration)*time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	})
}

func writeBrowserTelemetryError(w http.ResponseWriter, err error) {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	w.WriteHeader(http.StatusBadRequest)
}

func browserOperation(operation string) bool {
	switch operation {
	case "list_spaces", "list_threads", "open_thread", "follow_thread", "refresh_state",
		"create_thread", "publish", "create_task", "set_access", "copy_timeline":
		return true
	default:
		return false
	}
}

func browserOutcome(outcome string) bool {
	switch outcome {
	case "success", "request_error", "local_error":
		return true
	default:
		return false
	}
}
