// Package client is the shared Hive gRPC client for the CLI and the local MCP server.
package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/wire"
	pb "github.com/flemzord/hive/proto/hive/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type Client struct {
	conn    *grpc.ClientConn
	rpc     pb.HiveClient
	session api.Session
	devUser string
}

func NormalizeServerURL(value string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") || u.RawPath != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("Hive server URL must be https://host[:port] or http://loopback[:port], without credentials, path, query or fragment")
	}
	if u.Scheme == "http" && !strings.EqualFold(u.Hostname(), "localhost") && !net.ParseIP(u.Hostname()).IsLoopback() {
		return "", errors.New("HTTP is allowed only for a local Hive server on loopback")
	}
	if port := u.Port(); port != "" {
		if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
			return "", errors.New("invalid Hive server port")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("empty Hive server port")
	}
	u.Path = ""
	return u.String(), nil
}

func New(serverURL, devUser string, session api.Session) (*Client, error) {
	serverURL, err := NormalizeServerURL(serverURL)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(serverURL)
	port := u.Port()
	creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13})
	if u.Scheme == "http" {
		creds = insecure.NewCredentials()
		if port == "" {
			port = "80"
		}
	} else if devUser != "" {
		return nil, errors.New("a development user is valid only on local HTTP")
	} else if port == "" {
		port = "443"
	}
	address := net.JoinHostPort(u.Hostname(), port)
	conn, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(creds), grpc.WithNoProxy(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<20)))
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, rpc: pb.NewHiveClient(conn), session: session, devUser: devUser}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) Do(ctx context.Context, req api.Request) (api.Result, error) {
	if req.Op == "watch" {
		return api.Result{}, errors.New("use Watch for a stream")
	}
	timeout := 30 * time.Second
	if req.Waits() {
		if req.TimeoutMS <= 0 {
			timeout += time.Minute
		} else {
			timeout += time.Duration(req.TimeoutMS) * time.Millisecond
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out api.Result
	err := c.exchange(ctx, req, func(r api.Result) error { out = r; return nil })
	return out, err
}

func (c *Client) Watch(ctx context.Context, req api.Request, receive func(api.Result) error) error {
	if req.Op != "watch" || receive == nil {
		return errors.New("Watch requires a watch request and a callback")
	}
	return c.exchange(ctx, req, receive)
}

func (c *Client) exchange(ctx context.Context, req api.Request, receive func(api.Result) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if c.devUser != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "x-hive-dev-user", c.devUser)
	}
	stream, err := c.rpc.Exchange(ctx)
	if err != nil {
		return err
	}
	f := &pb.ClientFrame{Id: 1, Request: wire.EncodeRequest(req)}
	if c.session != (api.Session{}) {
		f.Session = &pb.Session{Id: c.session.ID, Tool: c.session.Tool, Name: c.session.Name}
	}
	if err = stream.Send(f); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if err = stream.CloseSend(); err != nil {
		return err
	}
	for {
		frame, err := stream.Recv()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			return fmt.Errorf("hive exchange: %w", err)
		}
		if frame.Id != f.Id {
			return errors.New("unexpected Hive response ID")
		}
		if fault := frame.GetError(); fault != nil {
			return &api.Error{Code: fault.Code, Message: fault.Message}
		}
		if frame.GetResult() == nil {
			return errors.New("empty Hive response")
		}
		result := wire.DecodeResult(frame.GetResult())
		if req.Op != "watch" || len(result.Messages) > 0 {
			if err = receive(result); err != nil {
				return err
			}
		}
		if frame.Done {
			return nil
		}
	}
}

// RetryEventRequest reports whether a failed event wait can resume at the same cursor.
func RetryEventRequest(err error) bool {
	switch status.Code(err) {
	case codes.Canceled, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded)
}
