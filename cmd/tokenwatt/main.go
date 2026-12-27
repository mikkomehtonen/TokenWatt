package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"tokenwatt/internal/app"
	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/doctor"
	"tokenwatt/internal/telemetry/factory"
)

func main() {
	if err := run(); err != nil {
		log.Printf("tokenwatt: %v", err)
		os.Exit(1)
	}
}

func run() error {
	return runArgs(os.Args[1:], os.Stdout, os.Stderr)
}

func runArgs(args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "doctor" {
		return runDoctor(args[1:], stdout, stderr)
	}

	flags := flag.NewFlagSet("tokenwatt", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "", "path to a JSON configuration file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 && flags.Arg(0) == "doctor" {
		doctorArgs := []string{"-config", *configPath}
		doctorArgs = append(doctorArgs, flags.Args()[1:]...)
		return runDoctor(doctorArgs, stdout, stderr)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return runServer(*configPath)
}

func runDoctor(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("tokenwatt doctor", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "", "path to a JSON configuration file")
	jsonOutput := flags.Bool("json", false, "write the diagnostic report as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected doctor argument %q", flags.Arg(0))
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report := doctor.Run(ctx, factory.New(cfg, clock.NewReal()))
	if *jsonOutput {
		if err := doctor.WriteJSON(stdout, report); err != nil {
			return fmt.Errorf("write doctor JSON: %w", err)
		}
		return nil
	}
	if err := doctor.WriteHuman(stdout, report); err != nil {
		return fmt.Errorf("write doctor report: %w", err)
	}
	return nil
}

func runServer(configPath string) error {
	cfg, err := config.Load(configPath)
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
