// Package tailnet binds Hive identities to personal devices on the embedded tailnet.
package tailnet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/server"
	"tailscale.com/client/tailscale/apitype"
)

type Lookup func(context.Context, string, netip.Addr) (*apitype.WhoIsResponse, error)

// Authenticate uses both addresses of the actual tsnet connection. The login
// name is a display hint: only the numeric Tailscale user ID identifies an owner.
func Authenticate(whoIs Lookup) server.Authenticate {
	return func(r *http.Request) (api.Identity, error) {
		dst, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if !ok || dst == nil || !dst.AddrPort().Addr().IsValid() {
			return api.Identity{}, errors.New("missing local tailnet address")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		peer, err := whoIs(ctx, r.RemoteAddr, dst.AddrPort().Addr().Unmap())
		if err != nil {
			return api.Identity{}, err
		}
		if peer == nil || peer.Node == nil || peer.UserProfile == nil || peer.Node.IsTagged() || peer.Node.User == 0 || peer.Node.User != peer.UserProfile.ID {
			return api.Identity{}, errors.New("not a personal Tailscale device")
		}
		profile := peer.UserProfile
		name := strings.TrimSpace(profile.DisplayName)
		if name == "" {
			name = profile.LoginName
		}
		handle, _, _ := strings.Cut(profile.LoginName, "@")
		return api.Identity{Login: fmt.Sprintf("ts:%d", profile.ID), Name: name, Handle: handle}, nil
	}
}
