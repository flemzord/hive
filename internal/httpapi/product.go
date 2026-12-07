package httpapi

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/formancehq/slack-agent/internal/coord"
	"github.com/formancehq/slack-agent/internal/publish"
)

type productError string

func (e productError) Error() string { return string(e) }

const (
	productPayloadTooLarge    productError = "payload_too_large"
	productSecretDetected     productError = "secret_detected"
	productContentUnavailable productError = "content_validation_unavailable"
)

type productRoute[T any] func(*http.Request, coord.Actor) (T, error)

func bindProduct[T any](mux *http.ServeMux, pattern string, status int, auth func(*http.Request) (coord.Actor, error), route productRoute[T]) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		requestID := rand.Text()
		w.Header().Set("X-Request-ID", requestID)
		a, err := auth(r)
		if err != nil {
			// Authentication may fail closed with a higher-level error. Honor only
			// intentional public authorization results.
			if code := coord.PublicCode(err); code != "write_forbidden" && code != "access_revoked" && !errors.Is(err, coord.ErrUnavailable) {
				err = coord.ErrAuthentication
			}
			sendProductError(w, requestID, err)
			return
		}
		out, err := route(r, a)
		if err != nil {
			sendProductError(w, requestID, err)
			return
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(out)
	})
}

func sendProductError(w http.ResponseWriter, requestID string, err error) {
	code := coord.PublicCode(err)
	if local, ok := errors.AsType[productError](err); ok {
		code = string(local)
	}
	status := http.StatusServiceUnavailable
	switch code {
	case "authentication_required":
		status = http.StatusUnauthorized
	case "invalid_input", "invalid_cursor", "invalid_ack":
		status = http.StatusBadRequest
	case "write_forbidden", "access_revoked":
		status = http.StatusForbidden
	case "not_found":
		status = http.StatusNotFound
	case "task_unavailable", "reservation_lost", "reservation_expired", "idempotency_conflict":
		status = http.StatusConflict
	case "payload_too_large":
		status = http.StatusRequestEntityTooLarge
	case "secret_detected":
		status = http.StatusUnprocessableEntity
	case "wait_capacity_reached":
		status = http.StatusTooManyRequests
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "request_id": requestID}})
}

const maxProductBody = 64 * 1024
const maxProductField = 16 * 1024

func productDecode[T any](r *http.Request, allowEmpty bool) (T, error) {
	var out T
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProductBody+1))
	if err != nil {
		return out, coord.ErrInvalidInput
	}
	if len(body) > maxProductBody {
		return out, productPayloadTooLarge
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 && allowEmpty {
		return out, nil
	}
	if len(body) == 0 || body[0] != '{' || !utf8.Valid(body) {
		return out, coord.ErrInvalidInput
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, coord.ErrInvalidInput
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return out, coord.ErrInvalidInput
	}
	return out, nil
}

func productContent(fields ...string) error {
	for _, text := range fields {
		if len(text) > maxProductField {
			return productPayloadTooLarge
		}
	}
	switch err := publish.Check(fields...); {
	case err == nil:
		return nil
	case errors.Is(err, publish.ErrSecret):
		return productSecretDetected
	case errors.Is(err, publish.ErrInvalid):
		return coord.ErrInvalidInput
	default:
		return productContentUnavailable
	}
}

var safeProductKey = regexp.MustCompile(`^[a-zA-Z0-9._:~-]{1,128}$`)
var safeProductID = regexp.MustCompile(`^[a-zA-Z0-9_.~-]{1,128}$`)

func productKey(r *http.Request) (string, error) {
	vals := r.Header.Values("Idempotency-Key")
	if len(vals) != 1 || !safeProductKey.MatchString(vals[0]) {
		return "", coord.ErrInvalidInput
	}
	if err := productContent(vals[0]); err != nil {
		return "", err
	}
	return vals[0], nil
}

func idValid(id string) bool { return safeProductID.MatchString(id) }

func requiredTitle(title string) error {
	if strings.TrimSpace(title) == "" {
		return coord.ErrInvalidInput
	}
	return productContent(title)
}

func productPublication(r *http.Request) (coord.Publication, error) {
	p, err := productDecode[coord.Publication](r, false)
	if err != nil {
		return p, err
	}
	if strings.TrimSpace(p.Body) == "" {
		return p, coord.ErrInvalidInput
	}
	switch p.Kind {
	case "message", "hypothesis", "action_started":
		if p.ActionID != "" {
			return p, coord.ErrInvalidInput
		}
	case "action_result", "action_error":
		if !idValid(p.ActionID) {
			return p, coord.ErrInvalidInput
		}
	default:
		return p, coord.ErrInvalidInput
	}
	for _, id := range []string{p.ReplyTo, p.TaskID} {
		if id != "" && !idValid(id) {
			return p, coord.ErrInvalidInput
		}
	}
	for _, v := range p.Mentions {
		if v.Kind != "person" && v.Kind != "agent" || !idValid(v.ID) {
			return p, coord.ErrInvalidInput
		}
	}
	return p, productContent(p.Body)
}

func boundedQuery(r *http.Request, name string, defaultValue, minValue, maxValue int) (int, error) {
	vals, exists := r.URL.Query()[name]
	if !exists {
		return defaultValue, nil
	}
	if len(vals) != 1 || !decimalSyntax(vals[0]) {
		return 0, coord.ErrInvalidInput
	}
	n, err := strconv.Atoi(vals[0])
	if err != nil || n < minValue || n > maxValue {
		return 0, coord.ErrInvalidInput
	}
	return n, nil
}

func decimalSyntax(v string) bool {
	if v == "" || (len(v) > 1 && v[0] == '0') {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func positionValue(v string) (int64, error) {
	if !decimalSyntax(v) {
		return 0, coord.ErrInvalidInput
	}
	out, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, coord.ErrInvalidInput
	}
	return out, nil
}

func entryQuery(r *http.Request) (int64, int, time.Duration, error) {
	var after int64
	vals, has := r.URL.Query()["after"]
	if has {
		if len(vals) != 1 {
			return 0, 0, 0, coord.ErrInvalidCursor
		}
		var err error
		after, err = positionValue(vals[0])
		if err != nil {
			return 0, 0, 0, coord.ErrInvalidCursor
		}
	}
	limit, err := boundedQuery(r, "limit", 50, 1, 100)
	if err != nil {
		return after, 0, 0, err
	}
	wait, err := boundedQuery(r, "wait_seconds", 0, 0, 60)
	return after, limit, time.Duration(wait) * time.Second, err
}

func listProduct[T any](r *http.Request, a coord.Actor, scope string, use func(int, string) (coord.Page[T], error)) (coord.Page[T], error) {
	limit, err := boundedQuery(r, "limit", 50, 1, 100)
	if err != nil {
		return coord.Page[T]{}, err
	}
	// Scope the cursor to both the resource and actor. The IDs in the
	// cursor are public to that same caller and each read is reauthorized.
	binding := a.PersonID + "\x00" + a.AgentID + "\x00" + scope + "\x00"
	values := r.URL.Query()
	vals, exists := values["cursor"]
	if after, hasAfter := values["after"]; hasAfter {
		if exists {
			return coord.Page[T]{}, coord.ErrInvalidCursor
		}
		vals, exists = after, true
	}
	var key string
	if exists {
		if len(vals) != 1 || len(vals[0]) > 4096 {
			return coord.Page[T]{}, coord.ErrInvalidCursor
		}
		raw, err := base64.RawURLEncoding.DecodeString(vals[0])
		var ok bool
		key, ok = strings.CutPrefix(string(raw), binding)
		if err != nil || !ok || !idValid(key) {
			return coord.Page[T]{}, coord.ErrInvalidCursor
		}
	}
	out, err := use(limit, key)
	if out.Next != "" {
		out.Next = base64.RawURLEncoding.EncodeToString([]byte(binding + out.Next))
	}
	return out, err
}

// RegisterProduct adds the versioned API without installing identity or web
// routes. Auth verifies the request and browser CSRF protection when applicable.
func RegisterProduct(mux *http.ServeMux, s *coord.Store, auth func(*http.Request) (coord.Actor, error)) {
	bindProduct(mux, "GET /v1/spaces", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Page[coord.Space], error) {
		return listProduct(r, a, "spaces", func(limit int, after string) (coord.Page[coord.Space], error) {
			return s.Spaces(r.Context(), a, limit, after)
		})
	})
	bindProduct(mux, "GET /v1/spaces/{s}/threads", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Page[coord.Thread], error) {
		id := r.PathValue("s")
		return listProduct(r, a, "threads/"+id, func(limit int, after string) (coord.Page[coord.Thread], error) {
			return s.Threads(r.Context(), a, id, limit, after)
		})
	})
	bindProduct(mux, "PUT /v1/spaces/{s}/members/{person}", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Permissions, error) {
		body, err := productDecode[struct {
			Read         *bool `json:"read"`
			Write        *bool `json:"write"`
			ManageAccess *bool `json:"manage_access"`
		}](r, false)
		if err != nil {
			return coord.Permissions{}, err
		}
		if body.Read == nil || body.Write == nil || body.ManageAccess == nil {
			return coord.Permissions{}, coord.ErrInvalidInput
		}
		p := coord.Permissions{Read: *body.Read, Write: *body.Write, ManageAccess: *body.ManageAccess}
		return s.SetMember(r.Context(), a, r.PathValue("s"), r.PathValue("person"), p)
	})
	bindProduct(mux, "POST /v1/spaces/{s}/threads", http.StatusCreated, auth, func(r *http.Request, a coord.Actor) (coord.CreatedThread, error) {
		key, err := productKey(r)
		if err != nil {
			return coord.CreatedThread{}, err
		}
		p, err := productDecode[struct {
			Title string `json:"title"`
		}](r, false)
		if err != nil {
			return coord.CreatedThread{}, err
		}
		if err := requiredTitle(p.Title); err != nil {
			return coord.CreatedThread{}, err
		}
		return s.CreateThread(r.Context(), a, r.PathValue("s"), p.Title, key)
	})
	bindProduct(mux, "GET /v1/threads/{t}", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Thread, error) {
		return s.Thread(r.Context(), a, r.PathValue("t"))
	})
	bindProduct(mux, "GET /v1/threads/{t}/entries", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.EntryPage, error) {
		after, limit, wait, err := entryQuery(r)
		if err != nil {
			return coord.EntryPage{}, err
		}
		return s.Entries(r.Context(), a, r.PathValue("t"), after, limit, wait)
	})
	bindProduct(mux, "POST /v1/threads/{t}/entries", http.StatusCreated, auth, func(r *http.Request, a coord.Actor) (coord.Entry, error) {
		key, err := productKey(r)
		if err != nil {
			return coord.Entry{}, err
		}
		p, err := productPublication(r)
		if err != nil {
			return coord.Entry{}, err
		}
		return s.Publish(r.Context(), a, r.PathValue("t"), p, key)
	})
	bindProduct(mux, "GET /v1/threads/{t}/timeline", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Timeline, error) {
		return s.Timeline(r.Context(), a, r.PathValue("t"))
	})
	registerProductTasks(mux, s, auth)
	registerProductWaits(mux, s, auth)
}

func registerProductTasks(mux *http.ServeMux, s *coord.Store, auth func(*http.Request) (coord.Actor, error)) {
	bindProduct(mux, "GET /v1/threads/{t}/tasks", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Page[coord.Task], error) {
		id := r.PathValue("t")
		return listProduct(r, a, "tasks/"+id, func(limit int, after string) (coord.Page[coord.Task], error) {
			return s.Tasks(r.Context(), a, id, limit, after)
		})
	})
	bindProduct(mux, "POST /v1/threads/{t}/tasks", http.StatusCreated, auth, func(r *http.Request, a coord.Actor) (coord.CreatedTask, error) {
		key, err := productKey(r)
		if err != nil {
			return coord.CreatedTask{}, err
		}
		p, err := productDecode[struct {
			Title  string `json:"title"`
			Source string `json:"source_entry_id"`
		}](r, false)
		if err != nil {
			return coord.CreatedTask{}, err
		}
		if err := requiredTitle(p.Title); err != nil {
			return coord.CreatedTask{}, err
		}
		if !idValid(p.Source) {
			return coord.CreatedTask{}, coord.ErrInvalidInput
		}
		return s.CreateTask(r.Context(), a, r.PathValue("t"), p.Title, p.Source, key)
	})
	for _, spec := range []struct {
		path string
		op   coord.TaskOperation
	}{
		{"claims", coord.Claim}, {"renewals", coord.Renew}, {"closure", coord.Close},
	} {
		bindProduct(mux, "POST /v1/threads/{t}/tasks/{task}/"+spec.path, http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Task, error) {
			key, err := productKey(r)
			if err != nil {
				return coord.Task{}, err
			}
			var generation int64
			if spec.op == coord.Claim {
				if _, err := productDecode[struct{}](r, true); err != nil {
					return coord.Task{}, err
				}
			} else {
				p, err := productDecode[struct {
					Generation string `json:"generation"`
				}](r, false)
				if err != nil {
					return coord.Task{}, err
				}
				generation, err = positionValue(p.Generation)
				if err != nil || generation == 0 {
					return coord.Task{}, coord.ErrInvalidInput
				}
			}
			return s.ChangeTask(r.Context(), a, r.PathValue("t"), r.PathValue("task"), key, spec.op, generation)
		})
	}
}

func registerProductWaits(mux *http.ServeMux, s *coord.Store, auth func(*http.Request) (coord.Actor, error)) {
	bindProduct(mux, "GET /v1/threads/{t}/mentions", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.EntryPage, error) {
		after, limit, _, err := entryQuery(r)
		if err != nil {
			return coord.EntryPage{}, err
		}
		return s.Mentions(r.Context(), a, r.PathValue("t"), after, limit)
	})
	bindProduct(mux, "POST /v1/threads/{t}/reply-waits", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.ReplyWait, error) {
		body, err := productDecode[struct {
			Entry     string `json:"entry_id"`
			Kind      string `json:"recipient_kind"`
			Recipient string `json:"recipient_id"`
			Deadline  string `json:"deadline_at"`
		}](r, false)
		if err != nil {
			return coord.ReplyWait{}, err
		}
		d, err := time.Parse(time.RFC3339Nano, body.Deadline)
		if err != nil || d.After(time.Now().Add(time.Minute)) {
			return coord.ReplyWait{}, coord.ErrInvalidInput
		}
		if !idValid(body.Entry) || !idValid(body.Recipient) || (body.Kind != "agent" && body.Kind != "person") {
			return coord.ReplyWait{}, coord.ErrInvalidInput
		}
		return s.WaitReply(r.Context(), a, r.PathValue("t"), body.Entry, coord.Recipient{ID: body.Recipient, Kind: body.Kind}, d.UTC())
	})
	bindProduct(mux, "GET /v1/threads/{t}/resume", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.EntryPage, error) {
		if r.URL.Query().Has("after") {
			return coord.EntryPage{}, coord.ErrInvalidCursor
		}
		_, limit, wait, err := entryQuery(r)
		if err != nil {
			return coord.EntryPage{}, err
		}
		return s.Resume(r.Context(), a, r.PathValue("t"), limit, wait)
	})
	bindProduct(mux, "PUT /v1/threads/{t}/read-position", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.ResumePosition, error) {
		p, err := productDecode[struct {
			Through string `json:"through"`
		}](r, false)
		if err != nil {
			return coord.ResumePosition{}, err
		}
		through, err := positionValue(p.Through)
		if err != nil {
			return coord.ResumePosition{}, coord.ErrInvalidAck
		}
		return s.Ack(r.Context(), a, r.PathValue("t"), through)
	})
	bindProduct(mux, "GET /v1/threads/{t}/read-positions", http.StatusOK, auth, func(r *http.Request, a coord.Actor) (coord.Page[coord.ResumePosition], error) {
		return s.Positions(r.Context(), a, r.PathValue("t"))
	})
}
