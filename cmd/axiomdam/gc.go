package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/config"
	"github.com/axiomdam/axiomdam/internal/datalock"
)

type cleanupOptions struct {
	Delete          bool
	BackupConfirmed bool
	TrashAge        time.Duration
}

type cleanupReport struct {
	DryRun            bool     `json:"dry_run"`
	TrashAssets       []string `json:"trash_assets"`
	TrashVersions     int      `json:"trash_versions"`
	RemovedRelations  int      `json:"removed_relations"`
	TemporaryFiles    int      `json:"temporary_files"`
	UnreferencedBlobs int      `json:"unreferenced_blobs"`
	ReclaimableBytes  int64    `json:"reclaimable_bytes"`
	RetainedBlobs     int      `json:"retained_blobs"`
}

func collectGarbage(arguments []string, output io.Writer) error {
	flags := flag.NewFlagSet("gc", flag.ContinueOnError)
	flags.SetOutput(output)
	options := cleanupOptions{}
	flags.BoolVar(&options.Delete, "delete", false, "apply the current cleanup plan; default is dry-run")
	flags.BoolVar(&options.BackupConfirmed, "backup-confirmed", false, "confirm a verified catalog and blob backup exists")
	flags.DurationVar(&options.TrashAge, "purge-trash-after", 0, "include trash older than this duration (minimum 24h); default retains all trash")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected gc arguments")
	}
	if options.Delete && !options.BackupConfirmed {
		return errors.New("deletion requires --backup-confirmed after verifying a matching catalog and blob backup")
	}
	if options.TrashAge != 0 && options.TrashAge < 24*time.Hour {
		return errors.New("trash retention must be at least 24h")
	}
	configuration, err := config.Load(version)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, timeout := context.WithTimeout(ctx, time.Hour)
	defer timeout()
	return cleanupStorage(ctx, configuration, options, output)
}

func cleanupStorage(ctx context.Context, configuration config.Config, options cleanupOptions, output io.Writer) error {
	if options.Delete && !options.BackupConfirmed {
		return errors.New("deletion requires a verified backup")
	}
	lock, err := datalock.Acquire(configuration.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	storage, err := catalog.Open(ctx, configuration.DatabaseURL)
	if err != nil {
		return err
	}
	defer storage.Close()
	release, err := storage.AcquireLease(ctx)
	if err != nil {
		return err
	}
	defer release()
	identity, err := storage.Identity(ctx)
	if err != nil {
		return err
	}
	blobs, err := blobstore.New(filepath.Join(configuration.DataDir, "blobs"))
	if err != nil {
		return err
	}
	if err := blobs.Bind(ctx, identity, nil, false); err != nil {
		return err
	}
	var cutoff *time.Time
	if options.TrashAge != 0 {
		value := time.Now().Add(-options.TrashAge)
		cutoff = &value
	}
	cleanup, err := storage.PrepareCleanup(ctx, cutoff)
	if err != nil {
		return err
	}
	defer cleanup.Close()
	temporaryRoot, temporaryFiles, err := stagedUploads(configuration.DataDir)
	if err != nil {
		return err
	}
	if temporaryRoot != nil {
		defer temporaryRoot.Close()
	}
	var temporaryBytes int64
	for _, file := range temporaryFiles {
		temporaryBytes += file.size
	}
	garbage, err := blobs.Unreferenced(ctx, cleanup.Roots)
	if err != nil {
		return err
	}
	report := cleanupReport{DryRun: !options.Delete, TrashAssets: cleanup.AssetIDs, TrashVersions: cleanup.Versions, RemovedRelations: cleanup.Relations,
		TemporaryFiles: len(temporaryFiles), UnreferencedBlobs: len(garbage.References), ReclaimableBytes: garbage.Bytes + temporaryBytes, RetainedBlobs: garbage.Retained}
	if options.Delete {
		if err := cleanup.Commit(ctx); err != nil {
			return err
		}
		if err := blobs.Collect(ctx, garbage); err != nil {
			return fmt.Errorf("metadata committed; some orphan chunks may remain, rerun gc to retry: %w", err)
		}
		for _, file := range temporaryFiles {
			if err := temporaryRoot.Remove(file.name); err != nil {
				return fmt.Errorf("metadata committed; temporary upload cleanup can be retried: %w", err)
			}
		}
	}
	return json.NewEncoder(output).Encode(report)
}

type stagedUpload struct {
	name string
	size int64
}

func stagedUploads(directory string) (*os.Root, []stagedUpload, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	temporary, err := root.OpenRoot("tmp")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	entries, err := temporary.Open(".")
	if err != nil {
		temporary.Close()
		return nil, nil, err
	}
	defer entries.Close()
	items, err := entries.ReadDir(-1)
	if err != nil {
		temporary.Close()
		return nil, nil, err
	}
	files := []stagedUpload{}
	for _, item := range items {
		if !strings.HasPrefix(item.Name(), "upload-") || !item.Type().IsRegular() {
			continue
		}
		info, err := item.Info()
		if err != nil {
			temporary.Close()
			return nil, nil, err
		}
		files = append(files, stagedUpload{name: item.Name(), size: info.Size()})
	}
	return temporary, files, nil
}
