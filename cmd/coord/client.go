package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const requestLimit = 64 << 10

type client struct {
	origin *url.URL
	http   http.Client
}

func parseOrigin(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || strings.Contains(raw, "#") {
		return nil
	}
	u.Path = ""
	return u
}

func newClient(raw string, source *http.Client) (*client, *failure) {
	origin := parseOrigin(raw)
	if origin == nil {
		return nil, &failure{Code: "invalid_input"}
	}
	httpClient := *source
	httpClient.Jar = nil
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if httpClient.Timeout == 0 {
		httpClient.Timeout = 75 * time.Second
	}
	return &client{origin: origin, http: httpClient}, nil
}

type wireResponse struct {
	status int
	json.RawMessage
}

func (c *client) call(ctx context.Context, method, path string, query url.Values, body io.Reader, contentType, token, key string) (wireResponse, *failure) {
	address := *c.origin
	address.Path = "/v1" + path
	address.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, address.String(), body)
	if err != nil {
		return wireResponse{}, &failure{Code: "invalid_input"}
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return wireResponse{}, &failure{Code: "temporarily_unavailable"}
	}
	defer resp.Body.Close()
	reader := io.Reader(resp.Body)
	if resp.StatusCode >= 300 || strings.HasPrefix(path, "/auth/") {
		reader = io.LimitReader(reader, requestLimit+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return wireResponse{}, &failure{Code: "temporarily_unavailable"}
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' || !json.Valid(data) {
		return wireResponse{}, &failure{Code: "temporarily_unavailable"}
	}
	return wireResponse{status: resp.StatusCode, RawMessage: data}, nil
}

var safeID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var productCodes = map[string]int{
	"invalid_input": 400, "invalid_cursor": 400, "invalid_ack": 400,
	"authentication_required": 401, "write_forbidden": 403, "access_revoked": 403,
	"not_found": 404, "task_unavailable": 409, "reservation_lost": 409, "reservation_expired": 409,
	"idempotency_conflict": 409, "payload_too_large": 413, "secret_detected": 422,
	"wait_capacity_reached": 429, "temporarily_unavailable": 503, "content_validation_unavailable": 503,
}

func requestProduct(ctx context.Context, c *client, cmd command, p profile) (any, *failure) {
	if p.Origin != c.origin.String() || p.Token == "" || !time.Now().Before(p.TokenExpiry) {
		return nil, &failure{Code: "authentication_required"}
	}
	contentType := ""
	var body io.Reader
	if len(cmd.body) != 0 {
		contentType = "application/json"
		body = bytes.NewReader(cmd.body)
	}
	result, problem := c.call(ctx, cmd.method, cmd.path, cmd.query, body, contentType, p.Token, cmd.key)
	if problem != nil {
		return nil, problem
	}
	if result.status >= 200 && result.status < 300 {
		return result.RawMessage, nil
	}
	var reply struct {
		Error failure `json:"error"`
	}
	if json.Unmarshal(result.RawMessage, &reply) != nil || productCodes[reply.Error.Code] != result.status {
		return nil, &failure{Code: "temporarily_unavailable"}
	}
	if !safeID.MatchString(reply.Error.RequestID) {
		reply.Error.RequestID = ""
	}
	return nil, &reply.Error
}
