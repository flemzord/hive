package cli

import (
	"context"
	"errors"
	"net"
	"strings"

	"github.com/flemzord/hive/internal/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// gRPC can flatten a DNS or TLS error into an Unavailable status. Keep the
// original detail so operators can distinguish the failing host and transport.
func accessDiagnostic(err error) string {
	code := status.Code(err)
	var fault *api.Error
	var dns *net.DNSError
	detail := strings.ToLower(err.Error())
	var hint string
	switch {
	case errors.As(err, &dns), strings.Contains(detail, "no such host"), strings.Contains(detail, "lookup "), strings.Contains(detail, "name resolution"):
		hint = "DNS lookup failed. Check the Hive URL, active Tailscale network and MagicDNS on this machine."
	case code == codes.Unauthenticated, code == codes.PermissionDenied,
		errors.As(err, &fault) && (fault.Code == "unauthenticated" || fault.Code == "forbidden"):
		hint = "Hive denied access. Check your personal Tailscale identity and workspace permissions."
	case strings.Contains(detail, "tls:"), strings.Contains(detail, "x509:"):
		hint = "TLS verification failed. Check the Hive URL and server certificate."
	case code == codes.Unavailable, code == codes.DeadlineExceeded, errors.Is(err, context.DeadlineExceeded):
		hint = "Cannot reach Hive. Check the server address, hived service and Tailscale access rules."
	default:
		return err.Error()
	}
	return hint + " " + err.Error()
}
