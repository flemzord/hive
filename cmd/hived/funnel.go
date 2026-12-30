package main

import (
	"net"

	"tailscale.com/tsnet"
)

type funnelNode interface {
	ListenFunnel(string, string, ...tsnet.FunnelOption) (net.Listener, error)
}

func listenWebhooks(cfg config, node funnelNode, address string) (net.Listener, string, error) {
	if cfg.dev {
		ln, err := net.Listen("tcp", cfg.webhookListen)
		if err != nil {
			return nil, "", err
		}
		return ln, "http://" + ln.Addr().String(), nil
	}
	// Up clears persisted Serve configuration on startup. Only this
	// listener accepts Funnel traffic, never Hive's tailnet-only :443.
	const port = ":8443"
	ln, err := node.ListenFunnel("tcp", port, tsnet.FunnelOnly())
	if err != nil {
		return nil, "", err
	}
	return ln, address + port, nil
}
