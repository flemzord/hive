// Package incidenthook translates signed public incident.io events into Hive messages.
package incidenthook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
)

type Route struct {
	Channel string   `yaml:"channel"`
	Events  []string `yaml:"events"`
}

var channel = regexp.MustCompile(`^(#?[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}|c:[0-9a-f]{24})$`)
var deliveryID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func ValidateRoutes(routes []Route) error {
	if len(routes) == 0 {
		return errors.New("at least one incident.io route is required")
	}
	for i, r := range routes {
		if !channel.MatchString(r.Channel) || len(r.Events) == 0 {
			return fmt.Errorf("incident.io route %d requires a valid channel and events", i+1)
		}
		for _, event := range r.Events {
			switch event {
			case "incident.created", "incident.updated", "incident.status_changed", "incident.resolved", "alert.firing", "alert.resolved":
			default:
				return fmt.Errorf("incident.io route %d: unsupported event %q", i+1, event)
			}
		}
	}
	return nil
}

func SigningKey(secret string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(secret, "whsec_")
	key, err := base64.StdEncoding.DecodeString(encoded)
	if !ok || err != nil || len(key) == 0 {
		return nil, errors.New("expected an incident.io whsec_ signing secret")
	}
	return key, nil
}

// Svix signs the original bytes and can send multiple signatures during rotation.
func verify(key []byte, h http.Header, body []byte, now time.Time) string {
	prefix := "webhook-"
	if h.Get(prefix+"id") == "" {
		prefix = "svix-"
	}
	id, ts := h.Get(prefix+"id"), h.Get(prefix+"timestamp")
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(key) == 0 || !deliveryID.MatchString(id) || sec < now.Unix()-300 || sec > now.Unix()+300 {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	io.WriteString(mac, id+"."+ts+".")
	mac.Write(body)
	want := mac.Sum(nil)
	for sig := range strings.FieldsSeq(h.Get(prefix + "signature")) {
		if value, ok := strings.CutPrefix(sig, "v1,"); ok {
			got, err := base64.StdEncoding.DecodeString(value)
			if err == nil && hmac.Equal(got, want) {
				return id
			}
		}
	}
	return ""
}

type Publisher func(context.Context, string, string, api.Request) (bool, error)

func New(key []byte, routes []Route, publish Publisher) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/webhooks/incidentio" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
		defer cancel()
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		id := verify(key, r.Header, body, time.Now())
		if id == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		req, err := message(body, id)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Labels != nil {
			event := req.Labels["type"] + "." + req.Labels["action"]
			for _, route := range routes {
				if slices.Contains(route.Events, event) {
					req.Channel = route.Channel
					break
				}
			}
		}
		if req.Channel == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		digest := sha256.Sum256(body)
		created, err := publish(ctx, id, hex.EncodeToString(digest[:]), req)
		switch {
		case err != nil:
			w.WriteHeader(http.StatusInternalServerError)
		case created:
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
}
