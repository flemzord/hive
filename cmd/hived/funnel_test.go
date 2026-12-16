package main

import (
	"errors"
	"io"
	"net"
	"reflect"
	"testing"

	"tailscale.com/tsnet"
)

func TestWebhookListenerScope(t *testing.T) {
	for _, args := range [][]string{
		{"--webhook-listen", "127.0.0.1:0"},
		{"--webhooks", "hooks.yaml", "--webhook-listen", "127.0.0.1:0"},
		{"--dev", "--webhooks", "hooks.yaml"},
		{"--dev", "--webhook-listen", "127.0.0.1:0"},
		{"--dev", "--webhooks", "hooks.yaml", "--webhook-listen", "0.0.0.0:8443"},
		{"--dev", "--webhooks", "hooks.yaml", "--webhook-listen", "[::]:8443"},
		{"--dev", "--webhooks", "hooks.yaml", "--webhook-listen", "localhost:8443"},
		{"--dev", "--webhooks", "hooks.yaml", "--webhook-listen", "127.0.0.1:"},
	} {
		if _, err := parse(args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	cfg, err := parse([]string{"--dev", "--webhooks", "hooks.yaml", "--webhook-listen", "127.0.0.1:0"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ln, url, err := listenWebhooks(cfg, nil, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if url != "http://"+ln.Addr().String()+"/webhooks/github" {
		t.Fatal(url)
	}
}

type testFunnel struct {
	t   *testing.T
	err error
}

func (f testFunnel) ListenFunnel(network, addr string, opts ...tsnet.FunnelOption) (net.Listener, error) {
	if network != "tcp" || addr != ":8443" || !reflect.DeepEqual(opts, []tsnet.FunnelOption{tsnet.FunnelOnly()}) {
		f.t.Fatalf("unexpected Funnel listener: %q %q %v", network, addr, opts)
	}
	if f.err != nil {
		return nil, f.err
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

func TestProductionFunnelOnly(t *testing.T) {
	cfg, err := parse([]string{"--webhooks", "hooks.yaml"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	const address = "https://hive.example.ts.net"
	denied := errors.New("Funnel unavailable")
	if ln, url, err := listenWebhooks(cfg, testFunnel{t, denied}, address); !errors.Is(err, denied) || ln != nil || url != "" {
		t.Fatalf("unexpected fallback: %v %q %v", ln, url, err)
	}
	ln, url, err := listenWebhooks(cfg, testFunnel{t, nil}, address)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if url != address+":8443/webhooks/github" {
		t.Fatal(url)
	}
}
