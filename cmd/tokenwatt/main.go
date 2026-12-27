package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"tokenwatt/internal/app"
	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
)

func main() {
	if err := run(); err != nil {
		log.Printf("tokenwatt: %v", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "path to a JSON configuration file")
	flag.Parse()
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Listen, err)
	}
	application, err := app.New(cfg, clock.NewReal())
	if err != nil {
		_ = listener.Close()
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("tokenwatt listening address=%s synthetic=%t", cfg.Listen, cfg.Collectors.Synthetic.Enabled)
	if err := application.Serve(ctx, listener); err != nil {
		return fmt.Errorf("application shutdown: %w", err)
	}
	log.Printf("tokenwatt shutdown complete synthetic=%t", cfg.Collectors.Synthetic.Enabled)
	return nil
}
