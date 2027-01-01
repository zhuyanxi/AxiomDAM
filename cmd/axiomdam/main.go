package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/config"
	"github.com/axiomdam/axiomdam/internal/datalock"
	"github.com/axiomdam/axiomdam/internal/httpapi"
	"github.com/axiomdam/axiomdam/web"
	"github.com/joho/godotenv"
)

var version = "0.2.0"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)
	if err := run(os.Args[1:], os.Stdout); err != nil {
		logger.Error("axiomdam stopped", "error", err)
		os.Exit(1)
	}
}

func run(arguments []string, output io.Writer) error {
	command := "serve"
	if len(arguments) > 0 {
		command, arguments = arguments[0], arguments[1:]
	}
	switch command {
	case "init":
		return initialize(arguments, output)
	case "version", "--version":
		_, err := fmt.Fprintln(output, "AxiomDAM "+version)
		return err
	case "help", "--help", "-h":
		_, err := fmt.Fprintln(output, "Usage: axiomdam [serve|init|version|healthcheck|gc|import]\n\ninit --port 8080 --database-port 54328 --path .env\ngc [--purge-trash-after 720h] [--delete --backup-confirmed]\nimport --source DIR --state-dir DIR [--api-url URL] [--collection-id UUID] [--dry-run]\nGC is offline and defaults to dry-run. Imports resume from a private JSONL checkpoint.\nConfiguration: .env and environment variables (environment takes precedence)")
		return err
	case "serve", "healthcheck", "gc", "import":
		if len(arguments) != 0 && command != "gc" && command != "import" {
			return errors.New("unexpected arguments; run axiomdam --help")
		}
		if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
			return errors.New("could not parse local .env configuration")
		}
		if command == "gc" {
			return collectGarbage(arguments, output)
		}
		if command == "import" {
			return importFolder(arguments, output)
		}
		if command == "healthcheck" {
			return healthcheck()
		}
		return serve()
	default:
		return errors.New("unknown command; run axiomdam --help")
	}
}

func serve() error {
	configuration, err := config.Load(version)
	if err != nil {
		return err
	}
	lock, err := datalock.Acquire(configuration.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	startup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	storage, err := catalog.Open(startup, configuration.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer storage.Close()
	release, err := storage.AcquireLease(startup)
	if err != nil {
		return err
	}
	defer release()
	blobs, err := blobstore.New(filepath.Join(configuration.DataDir, "blobs"))
	if err != nil {
		return fmt.Errorf("open Perkeep storage: %w", err)
	}
	identity, err := storage.Identity(startup)
	if err != nil {
		return err
	}
	roots, err := storage.BlobRoots(startup)
	if err != nil {
		return err
	}
	if err := blobs.Bind(startup, identity, roots, true); err != nil {
		return err
	}
	assets, err := web.Assets()
	if err != nil {
		return err
	}
	handler, err := httpapi.New(configuration, storage, blobs, assets, slog.Default())
	if err != nil {
		return err
	}
	server := &http.Server{Addr: configuration.Addr, Handler: handler,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Minute,
		WriteTimeout: 15 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10}
	listener, err := net.Listen("tcp", configuration.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	slog.Info("AxiomDAM ready", "version", version, "url", configuration.PublicURL, "listen", listener.Addr().String())
	select {
	case err := <-finished:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}

func healthcheck() error {
	address := os.Getenv("AXIOMDAM_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("invalid healthcheck address")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 4 * time.Second}
	response, err := client.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		return errors.New("application is not ready")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("application is not ready")
	}
	return nil
}
