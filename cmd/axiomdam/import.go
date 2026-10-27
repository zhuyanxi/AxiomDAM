package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/axiomdam/axiomdam/internal/ingest"
)

func importFolder(arguments []string, output io.Writer) error {
	flags := flag.NewFlagSet("import", flag.ContinueOnError)
	flags.SetOutput(output)
	source := flags.String("source", "", "source folder to scan")
	stateDirectory := flags.String("state-dir", "", "private directory for resumable checkpoint state")
	apiURL := flags.String("api-url", value("AXIOMDAM_IMPORT_API_URL", "http://localhost:8080"), "AxiomDAM API origin")
	collectionID := flags.String("collection-id", "", "optional collection UUID for imported assets")
	dryRun := flags.Bool("dry-run", false, "scan without contacting the API or writing checkpoint state")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *source == "" || *stateDirectory == "" {
		return errors.New("--source and --state-dir are required; run axiomdam import --help")
	}
	if !*dryRun && len(os.Getenv("AXIOMDAM_TOKEN")) < 32 {
		return errors.New("AXIOMDAM_TOKEN must contain at least 32 characters")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	_, err := ingest.Run(ctx, ingest.Options{Source: *source, StateDir: *stateDirectory, APIURL: *apiURL,
		Token: os.Getenv("AXIOMDAM_TOKEN"), CollectionID: *collectionID, DryRun: *dryRun}, output)
	return err
}

func value(name, fallback string) string {
	if result := os.Getenv(name); result != "" {
		return result
	}
	return fallback
}
