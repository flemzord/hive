package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/cli"
	"github.com/flemzord/hive/internal/client"
)

var version = "dev"

func main() { os.Exit(run()) }

func run() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	cmd := cli.New(version, func(serverURL, devUser string, session api.Session) (cli.Connection, error) {
		return client.New(serverURL, devUser, session)
	})
	if err := cmd.ExecuteContext(ctx); err != nil {
		_ = cli.WriteError(os.Stderr, err)
		return 1
	}
	return 0
}
