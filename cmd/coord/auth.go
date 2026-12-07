package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/formancehq/slack-agent/internal/publish"
)

type pending struct {
	Code     string    `json:"code"`
	Expiry   time.Time `json:"expiry"`
	Interval int       `json:"interval"`
	NextPoll time.Time `json:"next_poll,omitzero"`
}

type deviceAuthorization struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type approvalInstructions struct {
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

func startDevice(ctx context.Context, c *client, store profileStore, form url.Values) (any, *failure) {
	p, err := store.load()
	if err != nil {
		return nil, &failure{Code: "secure_runtime_required"}
	}
	if p.Origin != c.origin.String() {
		p = profile{Origin: c.origin.String()}
	}
	if p.AgentID != "" {
		form.Set("agent_id", p.AgentID)
	}
	response, problem := c.authCall(ctx, "/auth/device", form)
	if problem != nil {
		return nil, problem
	}
	var data deviceAuthorization
	if err := json.Unmarshal(response.RawMessage, &data); err != nil || data.DeviceCode == "" ||
		!publish.ValidID(data.UserCode) || !validApprovalURI(c.origin, data.VerificationURI) ||
		data.ExpiresIn < 1 || data.ExpiresIn > 600 || data.Interval < 0 || data.Interval > 60 {
		return nil, &failure{Code: "temporarily_unavailable"}
	}
	if data.Interval == 0 {
		data.Interval = 5
	}
	now := time.Now()
	p.Device = &pending{
		Code: data.DeviceCode, Expiry: now.Add(time.Duration(data.ExpiresIn) * time.Second),
		Interval: data.Interval, NextPoll: now.Add(time.Duration(data.Interval) * time.Second),
	}
	if err := store.save(p); err != nil {
		return nil, &failure{Code: "secure_runtime_required"}
	}
	return approvalInstructions{data.UserCode, data.VerificationURI, data.ExpiresIn, data.Interval}, nil
}

func validApprovalURI(origin *url.URL, raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == origin.Scheme && u.Host == origin.Host && u.User == nil &&
		u.Fragment == "" && u.Path == "/device" && u.RawPath == "" && u.RawQuery == "" &&
		!u.ForceQuery && !strings.Contains(raw, "#")
}

func finishDevice(ctx context.Context, c *client, store profileStore) (any, *failure) {
	p, err := store.load()
	if err != nil {
		return nil, &failure{Code: "secure_runtime_required"}
	}
	if p.Origin != c.origin.String() || p.Device == nil {
		return nil, &failure{Code: "authentication_required"}
	}
	deadlineCtx, cancel := context.WithDeadline(ctx, p.Device.Expiry)
	defer cancel()
	for {
		if !waitForPoll(deadlineCtx, p.Device.NextPoll) {
			if ctx.Err() != nil {
				return nil, &failure{Code: "temporarily_unavailable"}
			}
			return clearDevice(store, p, &failure{Code: "expired_token"})
		}
		p.Device.NextPoll = time.Now().Add(time.Duration(p.Device.Interval) * time.Second)
		if err := store.save(p); err != nil {
			return nil, &failure{Code: "secure_runtime_required"}
		}
		response, problem := c.authCall(deadlineCtx, "/auth/token", url.Values{
			"client_id": {"coord"}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {p.Device.Code},
		})
		if problem == nil {
			return completeDevice(store, p, response)
		}
		switch problem.Code {
		case "authorization_pending":
			continue
		case "slow_down":
			p.Device.Interval += 5
			p.Device.NextPoll = time.Now().Add(time.Duration(p.Device.Interval) * time.Second)
			if err := store.save(p); err != nil {
				return nil, &failure{Code: "secure_runtime_required"}
			}
		case "access_denied", "expired_token", "invalid_grant":
			return clearDevice(store, p, problem)
		default:
			return nil, problem
		}
	}
}

func clearDevice(store profileStore, p profile, problem *failure) (any, *failure) {
	p.Device = nil
	if err := store.save(p); err != nil {
		return nil, &failure{Code: "secure_runtime_required"}
	}
	return nil, problem
}

func completeDevice(store profileStore, p profile, response wireResponse) (any, *failure) {
	var data struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
		AgentID     string `json:"agent_id"`
	}
	if err := json.Unmarshal(response.RawMessage, &data); err != nil || data.AccessToken == "" ||
		!strings.EqualFold(data.TokenType, "Bearer") || data.ExpiresIn < 1 || data.ExpiresIn > 900 ||
		!publish.ValidID(data.AgentID) {
		return nil, &failure{Code: "temporarily_unavailable"}
	}
	p.Token = data.AccessToken
	p.AgentID = data.AgentID
	p.TokenExpiry = time.Now().UTC().Add(time.Duration(data.ExpiresIn) * time.Second)
	p.Device = nil
	if err := store.save(p); err != nil {
		return nil, &failure{Code: "secure_runtime_required"}
	}
	return struct {
		AgentID   string    `json:"agent_id"`
		ExpiresAt time.Time `json:"expires_at"`
	}{p.AgentID, p.TokenExpiry}, nil
}

func waitForPoll(ctx context.Context, nextPoll time.Time) bool {
	timer := time.NewTimer(time.Until(nextPoll))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func (c *client) authCall(ctx context.Context, path string, form url.Values) (wireResponse, *failure) {
	response, problem := c.call(ctx, http.MethodPost, path, nil, strings.NewReader(form.Encode()),
		"application/x-www-form-urlencoded", "", "")
	if problem != nil {
		return wireResponse{}, problem
	}
	if response.status >= 200 && response.status < 300 {
		return response, nil
	}
	var reply struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(response.RawMessage, &reply) == nil {
		switch reply.Error {
		case "authorization_pending", "slow_down", "access_denied", "expired_token", "invalid_grant",
			"invalid_request", "unsupported_grant_type", "unauthorized_client":
			return wireResponse{}, &failure{Code: reply.Error}
		}
	}
	return wireResponse{}, &failure{Code: "temporarily_unavailable"}
}
