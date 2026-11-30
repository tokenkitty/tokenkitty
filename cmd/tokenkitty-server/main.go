// Command tokenkitty-server runs the Tokenkitty API, ingest pipeline and dashboard.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/tokenkitty/tokenkitty/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := server.Run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
