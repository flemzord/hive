package identity

import (
	"errors"
	"strings"
	"testing"
)

func TestBootstrapRejectsIncompatibleIDAndSecret(t *testing.T) {
	secret := "ghp_" + strings.Repeat("X", 36)
	for _, bootstrap := range []BootstrapSpace{
		{Subject: "subject", SpaceID: "incident.prod", SpaceName: "Incident"},
		{Subject: "subject", SpaceID: secret, SpaceName: "Incident"},
		{Subject: "subject", SpaceID: "incident", SpaceName: secret},
		{SpaceID: "incident", SpaceName: "Incident"},
	} {
		err := bootstrap.Validate()
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("invalid configuration must fail without exposing input")
		}
	}
}

func TestBootstrapCreatesSpaceAndAuditOnceForConfiguredSubject(t *testing.T) {
	db, _ := openIdentityFixture(t)
	svc := &Service{db: db, issuer: "issuer", bootstrap: BootstrapSpace{
		Subject: "subject", SpaceID: "new-space", SpaceName: "New space",
	}}
	ctx := t.Context()
	for _, login := range [][2]string{{"other-issuer", "subject"}, {"issuer", "other"}} {
		if _, err := svc.createSession(ctx, login[0], login[1], "Different account"); err != nil {
			t.Fatal(err)
		}
	}
	assertBootstrapState(t, svc, 0)
	if _, err := svc.createSession(ctx, "issuer", "subject", "Name"); err != nil {
		t.Fatal(err)
	}
	assertBootstrapState(t, svc, 1)
	if _, err := db.ExecContext(ctx, `UPDATE memberships SET can_read=0,can_write=0,can_manage_access=0
		WHERE space_id='new-space' AND person_id='person'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.createSession(ctx, "issuer", "subject", "Name"); err != nil {
		t.Fatal(err)
	}
	assertBootstrapState(t, svc, 1)
	var restored bool
	if err := db.QueryRowContext(ctx, `SELECT can_manage_access FROM memberships
		WHERE space_id='new-space' AND person_id='person'`).Scan(&restored); err != nil || restored {
		t.Fatalf("repeated login must not restore withdrawn rights: %v, %v", restored, err)
	}
}

func TestBootstrapRollsBackSpaceAndRightsWhenAuditFails(t *testing.T) {
	db, _ := openIdentityFixture(t)
	svc := &Service{db: db, issuer: "issuer", bootstrap: BootstrapSpace{
		Subject: "subject", SpaceID: "new-space", SpaceName: "New space",
	}}
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER bootstrap_audit_failure BEFORE INSERT ON access_audit
		WHEN NEW.operation='space_bootstrap' BEGIN SELECT RAISE(FAIL,'fixture audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	bearer, err := svc.createSession(ctx, "issuer", "subject", "Name")
	if bearer != "" || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("failed audit must prevent a successful session: %v", err)
	}
	assertBootstrapState(t, svc, 0)
}

func assertBootstrapState(t *testing.T, svc *Service, count int) {
	t.Helper()
	var spaces, memberships, audits int
	if err := svc.db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM spaces WHERE space_id='new-space' AND name='New space'),
		(SELECT count(*) FROM memberships WHERE space_id='new-space' AND person_id='person'),
		(SELECT count(*) FROM access_audit WHERE space_id='new-space' AND person_id='person'
		 AND agent_id IS NULL AND operation='space_bootstrap' AND outcome='accepted')`).
		Scan(&spaces, &memberships, &audits); err != nil || spaces != count || memberships != count || audits != count {
		t.Fatalf("bootstrap counts: %d spaces, %d memberships, %d audits; want %d each (%v)", spaces, memberships, audits, count, err)
	}
}
