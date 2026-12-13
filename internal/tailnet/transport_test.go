//go:build tailnettest && linux

package tailnet_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/engine"
	"github.com/flemzord/hive/internal/server"
	"github.com/flemzord/hive/internal/tailnet"
	"github.com/flemzord/hive/internal/wire"
	pb "github.com/flemzord/hive/proto/hive/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"tailscale.com/feature/buildfeatures"
	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func testCertificate(t *testing.T, name string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}, roots
}

// Exercise the real network stack and WhoIsForIP without enrolling any external device.
func TestTailnetWorkspace(t *testing.T) {
	if buildfeatures.HasLogTail || buildfeatures.HasNetLog || os.Getenv("TS_NO_LOGS_NO_SUPPORT") != "true" {
		t.Fatal("use scripts/test-tailnet.sh")
	}
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	control := &testcontrol.Server{
		DERPMap:   integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"),
		DNSConfig: &tailcfg.DNSConfig{Proxied: true}, MagicDNSDomain: "test.ts.net", Logf: logger.Discard,
	}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	up := func(name string) (*tsnet.Server, tailcfg.UserID) {
		node := &tsnet.Server{Dir: t.TempDir(), Hostname: name, ControlURL: control.HTTPTestServer.URL, UserLogf: logger.Discard}
		t.Cleanup(func() { _ = node.Close() })
		status, err := node.Up(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return node, status.Self.UserID
	}
	hive, _ := up("hive")
	alice, aliceID := up("alice")
	bruno, brunoID := up("bruno")
	if aliceID == brunoID {
		t.Fatal("distinct user profiles required")
	}
	client, err := hive.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	store, err := engine.Open(":memory:", engine.Options{Admins: []string{fmt.Sprintf("ts:%d", aliceID)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const host = "hive.test.ts.net"
	cert, roots := testCertificate(t, host)
	app := server.New(store, tailnet.Authenticate(client.WhoIsForIP), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := &http.Server{Handler: app, Protocols: server.Protocols(false), ReadHeaderTimeout: 5 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}}
	ln, err := hive.Listen("tcp", ":443")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { srv.Close(); <-done })
	ip, _ := hive.TailscaleIPs()
	address := net.JoinHostPort(ip.String(), "443")
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: host}
	httpAction := func(node *tsnet.Server, body string) api.Result {
		t.Helper()
		tr := &http.Transport{TLSClientConfig: tlsConfig.Clone(), ForceAttemptHTTP2: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return node.Dial(ctx, network, address)
		}}
		defer tr.CloseIdleConnections()
		r, err := http.NewRequestWithContext(ctx, "POST", "https://"+host+"/api/v1/action", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Hive-Dev-User", fmt.Sprintf("ts:%d", aliceID))
		resp, err := (&http.Client{Transport: tr}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || resp.ProtoMajor != 2 {
			t.Fatalf("HTTP %s: %s", resp.Proto, resp.Status)
		}
		var result api.Result
		if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	a := httpAction(alice, `{"op":"state"}`).Me
	b := httpAction(bruno, `{"op":"state"}`).Me
	if a.ID == b.ID || a.Role != "admin" || b.Role != "member" {
		t.Fatalf("admission: %+v %+v", a, b)
	}
	ch := httpAction(alice, `{"op":"create","name":"backend"}`).Channel
	conn, err := grpc.NewClient("passthrough:///"+host+":443", grpc.WithNoProxy(), grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return bruno.Dial(ctx, "tcp", address) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stream, err := pb.NewHiveClient(conn).Exchange(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.CloseSend()
	var session *pb.Session = &pb.Session{Id: "codex-team", Name: "API", Tool: "codex"}
	for i, r := range []api.Request{{Op: "state"}, {Op: "join", Channel: ch.ID}, {Op: "send", Channel: ch.ID, Text: "@channel ready"}} {
		if err := stream.Send(&pb.ClientFrame{Id: uint64(i + 1), Session: session, Request: wire.EncodeRequest(r)}); err != nil {
			t.Fatal(err)
		}
		session = nil
		frame, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if frame.GetError() != nil || !frame.Done {
			t.Fatalf("gRPC %s: %v", r.Op, frame)
		}
		if i == 0 && frame.GetResult().GetMe().GetOwnerId() != b.ID {
			t.Fatal("agent owner differs from the verified tailnet identity")
		}
	}
	if got := httpAction(alice, `{"op":"inbox"}`).Notifications; len(got) != 1 || got[0].Message.Text != "@channel ready" {
		t.Fatalf("shared inbox: %v", got)
	}
}
