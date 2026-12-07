package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/formancehq/slack-agent/internal/publish"
	"github.com/formancehq/slack-agent/internal/storage"
)

const (
	DeviceClientID  = "coord"
	DeviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"
)

var (
	ErrInvalidRequest       = errors.New("invalid_request")
	ErrAuthorizationPending = errors.New("authorization_pending")
	ErrSlowDown             = errors.New("slow_down")
	ErrExpiredToken         = errors.New("expired_token")
	ErrAccessDenied         = errors.New("access_denied")
)

type DeviceRequest struct {
	SpaceID, AgentName, AgentID string
	WantsWrite                  bool
}

type DeviceCode struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type Approval struct {
	SpaceName, AgentName, AgentID, UserCode string
	CanWrite                                bool
}

type DeviceToken struct {
	Token     string `json:"access_token"`
	TokenType string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	AgentID   string `json:"agent_id"`
}

type Grant struct {
	GrantID, AgentName, SpaceName string
	ExpiresAt                     time.Time
}

type rateWindow struct {
	count int
	until time.Time
}

func (s *Service) permit(window *rateWindow, count int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !window.until.After(now) {
		window.until, window.count = now.Add(time.Minute), 0
	}
	if window.count >= count {
		return false
	}
	window.count++
	return true
}

func encodeSecret(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func (s *Service) StartDevice(ctx context.Context, input DeviceRequest) (_ DeviceCode, err error) {
	name := strings.TrimSpace(input.AgentName)
	if !publish.ValidID(input.SpaceID) || (input.AgentID != "" && !publish.ValidID(input.AgentID)) || name == "" || len(name) > 128 {
		return DeviceCode{}, ErrInvalidRequest
	}
	if err := publish.Check(name, input.SpaceID, input.AgentID); err != nil {
		return DeviceCode{}, ErrInvalidRequest
	}
	if !s.permit(&s.deviceStarts, 120) {
		return DeviceCode{}, ErrSlowDown
	}
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	tx, err := s.beginStorage(ctx)
	if err != nil {
		return DeviceCode{}, err
	}
	defer s.finishStorage(ctx, tx, time.Now(), &err)
	now := time.Now()
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_requests WHERE expires_at<?1`, now.Add(-10*time.Minute).UnixMicro()); err != nil {
		return DeviceCode{}, err
	}
	for range 3 {
		code, user := rand.Text(), rand.Text()[:8]
		deviceHash, userHash := digest(code), digest(user)
		result, err := tx.ExecContext(ctx, `INSERT INTO device_requests
			(device_hash,user_hash,space_id,requested_agent_id,agent_name,wants_write,expires_at,next_attempt_at,interval_seconds)
			VALUES(?1,?2,?3,?4,?5,?6,?7,?8,5)
			ON CONFLICT DO NOTHING`, deviceHash[:], userHash[:], input.SpaceID, input.AgentID, name, input.WantsWrite,
			now.Add(5*time.Minute).UnixMicro(), now.UnixMicro())
		if err != nil {
			return DeviceCode{}, err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return DeviceCode{}, err
		}
		if inserted == 1 {
			if err := tx.Commit(); err != nil {
				return DeviceCode{}, err
			}
			return DeviceCode{DeviceCode: code, UserCode: user[:4] + "-" + user[4:], VerificationURI: s.VerificationURL(), ExpiresIn: 300, Interval: 5}, nil
		}
	}
	return DeviceCode{}, ErrUnavailable
}

func normalizedCode(userCode string) (string, bool) {
	code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(userCode), "-", ""))
	if len(code) != 8 {
		return "", false
	}
	for _, c := range code {
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return "", false
		}
	}
	return code, true
}

func human(principal Principal) bool {
	return principal.PersonID != "" && principal.SessionID != "" && principal.AgentID == ""
}

func (s *Service) InspectDevice(ctx context.Context, principal Principal, userCode string) (_ Approval, err error) {
	if !human(principal) {
		return Approval{}, ErrUnauthenticated
	}
	code, ok := normalizedCode(userCode)
	if !ok {
		return Approval{}, ErrNotFound
	}
	if !s.permit(&s.userChecks, 90) {
		return Approval{}, ErrSlowDown
	}
	hash := digest(code)
	result := Approval{UserCode: code[:4] + "-" + code[4:]}
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	tx, err := s.beginStorage(ctx)
	if err != nil {
		return Approval{}, err
	}
	defer s.finishStorage(ctx, tx, time.Now(), &err)
	now := time.Now()
	if err := currentSession(ctx, tx, now, principal); err != nil {
		return Approval{}, err
	}
	var space string
	err = tx.QueryRowContext(ctx, `SELECT d.space_id, spaces.name, coalesce(existing.display_name,d.agent_name),d.requested_agent_id,
		d.wants_write AND m.can_write
		FROM device_requests d JOIN spaces USING(space_id)
		JOIN memberships m USING(space_id)
		LEFT JOIN agents existing ON existing.agent_id=d.requested_agent_id AND existing.person_id=m.person_id
		WHERE d.user_hash=?1 AND m.person_id=?2 AND m.can_read
		AND d.person_id IS NULL AND NOT d.refused AND NOT d.consumed AND d.expires_at>?3
		AND (d.requested_agent_id='' OR existing.agent_id IS NOT NULL)`, hash[:], principal.PersonID, now.UnixMicro()).
		Scan(&space, &result.SpaceName, &result.AgentName, &result.AgentID, &result.CanWrite)
	if errors.Is(err, sql.ErrNoRows) {
		return Approval{}, ErrNotFound
	}
	if err != nil {
		return Approval{}, err
	}
	if err := audit(ctx, tx, now, principal.PersonID, result.AgentID, space, "device_inspect"); err != nil {
		return Approval{}, err
	}
	if err := tx.Commit(); err != nil {
		return Approval{}, err
	}
	return result, nil
}

func (s *Service) ApproveDevice(ctx context.Context, principal Principal, userCode string, allow, allowWrite bool) (err error) {
	if !human(principal) {
		return ErrUnauthenticated
	}
	code, ok := normalizedCode(userCode)
	if !ok {
		return ErrNotFound
	}
	if !s.permit(&s.userChecks, 90) {
		return ErrSlowDown
	}
	hash := digest(code)
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	tx, err := s.beginStorage(ctx)
	if err != nil {
		return err
	}
	defer s.finishStorage(ctx, tx, time.Now(), &err)
	now := time.Now()
	var space, agentID, name string
	var wantsWrite bool
	err = tx.QueryRowContext(ctx, `SELECT space_id,requested_agent_id,agent_name,wants_write FROM device_requests
		WHERE user_hash=?1 AND person_id IS NULL AND NOT refused AND NOT consumed AND expires_at>?2`,
		hash[:], now.UnixMicro()).Scan(&space, &agentID, &name, &wantsWrite)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	access, err := deviceAccess(ctx, tx, space, principal.PersonID)
	if err != nil {
		return err
	}
	if !access.read {
		return ErrNotFound
	}
	if err := currentSession(ctx, tx, now, principal); err != nil {
		return err
	}
	if agentID != "" {
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT agent_id FROM agents WHERE agent_id=?1 AND person_id=?2`, agentID, principal.PersonID).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
	}
	if !allow {
		if _, err := tx.ExecContext(ctx, `UPDATE device_requests SET refused=true WHERE user_hash=?1`, hash[:]); err != nil {
			return err
		}
		if err := audit(ctx, tx, now, principal.PersonID, agentID, space, "device_deny"); err != nil {
			return err
		}
	} else {
		if agentID == "" {
			agentID = rand.Text()
			if _, err := tx.ExecContext(ctx, `INSERT INTO agents(agent_id,person_id,display_name) VALUES(?1,?2,?3)`, agentID, principal.PersonID, name); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_requests SET person_id=?2,agent_id=?3,approved_write=?4 WHERE user_hash=?1`,
			hash[:], principal.PersonID, agentID, wantsWrite && allowWrite && access.write); err != nil {
			return err
		}
		if err := audit(ctx, tx, now, principal.PersonID, agentID, space, "device_approve"); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func (s *Service) ExchangeDevice(ctx context.Context, deviceCode string) (_ DeviceToken, err error) {
	if len(deviceCode) < 26 || !publish.ValidID(deviceCode) {
		return DeviceToken{}, ErrInvalidRequest
	}
	hash := digest(deviceCode)
	ctx, cancel := context.WithTimeout(ctx, storage.OperationTimeout)
	defer cancel()
	tx, err := s.beginStorage(ctx)
	if err != nil {
		return DeviceToken{}, err
	}
	defer s.finishStorage(ctx, tx, time.Now(), &err)
	now := time.Now()
	var space, personID, agentID string
	var approvedWrite, refused, consumed bool
	var expiry, next int64
	var interval int
	err = tx.QueryRowContext(ctx, `SELECT space_id,coalesce(person_id,''),coalesce(agent_id,''),approved_write,refused,consumed,
		expires_at,next_attempt_at,interval_seconds FROM device_requests WHERE device_hash=?1`, hash[:]).
		Scan(&space, &personID, &agentID, &approvedWrite, &refused, &consumed, &expiry, &next, &interval)
	if errors.Is(err, sql.ErrNoRows) {
		return DeviceToken{}, ErrExpiredToken
	}
	if err != nil {
		return DeviceToken{}, err
	}
	if consumed || expiry <= now.UnixMicro() {
		return DeviceToken{}, ErrExpiredToken
	}
	if refused {
		return DeviceToken{}, ErrAccessDenied
	}
	if next > now.UnixMicro() || personID == "" {
		result := ErrAuthorizationPending
		if next > now.UnixMicro() {
			interval = min(interval+5, 30)
			result = ErrSlowDown
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_requests SET interval_seconds=?2,
			next_attempt_at=?3 WHERE device_hash=?1`, hash[:], interval, now.Add(time.Duration(interval)*time.Second).UnixMicro()); err != nil {
			return DeviceToken{}, err
		}
		if err := tx.Commit(); err != nil {
			return DeviceToken{}, err
		}
		return DeviceToken{}, result
	}
	access, err := deviceAccess(ctx, tx, space, personID)
	if err != nil {
		return DeviceToken{}, err
	}
	if !access.read {
		return DeviceToken{}, ErrAccessDenied
	}
	token := rand.Text()
	tokenHash := digest(token)
	if _, err := tx.ExecContext(ctx, `INSERT INTO grants(grant_id,person_id,agent_id,space_id,can_read,can_write,token_hash,expires_at)
		VALUES(?1,?2,?3,?4,true,?5,?6,?7)`,
		rand.Text(), personID, agentID, space, approvedWrite && access.write, tokenHash[:], now.Add(15*time.Minute).UnixMicro()); err != nil {
		return DeviceToken{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE device_requests SET consumed=true WHERE device_hash=?1", hash[:]); err != nil {
		return DeviceToken{}, err
	}
	if err := audit(ctx, tx, now, personID, agentID, space, "grant_issue"); err != nil {
		return DeviceToken{}, err
	}
	if err := tx.Commit(); err != nil {
		return DeviceToken{}, err
	}
	return DeviceToken{Token: token, TokenType: "Bearer", ExpiresIn: 900, AgentID: agentID}, nil
}

type permissions struct{ read, write bool }

func deviceAccess(ctx context.Context, tx *sql.Tx, spaceID, personID string) (permissions, error) {
	var access permissions
	err := tx.QueryRowContext(ctx, "SELECT can_read,can_write FROM memberships WHERE space_id=?1 AND person_id=?2",
		spaceID, personID).Scan(&access.read, &access.write)
	if errors.Is(err, sql.ErrNoRows) {
		return permissions{}, nil
	}
	if err != nil {
		return permissions{}, err
	}
	return access, nil
}

func currentSession(ctx context.Context, tx *sql.Tx, now time.Time, principal Principal) error {
	var current string
	err := tx.QueryRowContext(ctx, `SELECT person_id FROM sessions WHERE session_id=?1 AND person_id=?2 AND expires_at>?3`,
		principal.SessionID, principal.PersonID, now.UnixMicro()).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnauthenticated
	}
	return err
}
