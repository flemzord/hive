package tailnet_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/flemzord/hive/internal/tailnet"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

func TestVerifiedIdentity(t *testing.T) {
	q := httptest.NewRequest("GET", "https://hive.team.ts.net/api/v1/events", nil)
	q.RemoteAddr = "100.64.0.2:14566"
	q.Header.Set("X-Hive-Dev-User", "admin")
	q.Header.Set("X-Forwarded-For", "100.64.0.3")
	q.Header.Set("Tailscale-User-Login", "admin@example.org")
	dst := netip.MustParseAddr("100.64.0.1")
	ctx := context.WithValue(t.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.AddrPortFrom(dst, 443)))
	q = q.WithContext(ctx)
	response := &apitype.WhoIsResponse{Node: &tailcfg.Node{User: 42}, UserProfile: &tailcfg.UserProfile{ID: 42, LoginName: "alice@work.test", DisplayName: "Alice"}}
	auth := tailnet.Authenticate(func(_ context.Context, remote string, local netip.Addr) (*apitype.WhoIsResponse, error) {
		if remote != q.RemoteAddr || local != dst {
			t.Fatalf("incorrect address pair: %s %s", remote, local)
		}
		return response, nil
	})
	id, err := auth(q)
	if err != nil || id.Login != "ts:42" || id.Handle != "alice" || id.Name != "Alice" {
		t.Fatalf("wrong personal identity: %+v %v", id, err)
	}
	response.Node.Tags = []string{"tag:runner"}
	if _, err = auth(q); err == nil {
		t.Fatal("tagged nodes have no human owner")
	}
	response.Node.Tags = nil
	response.UserProfile.ID = 99
	if _, err = auth(q); err == nil {
		t.Fatal("inconsistent profile accepted")
	}
	response = nil
	if _, err = auth(q); err == nil {
		t.Fatal("unknown peer accepted")
	}
}
