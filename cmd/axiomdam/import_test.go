package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportDryRunDoesNotWriteCheckpointOrRequireCredentials(t *testing.T) {
	t.Setenv("AXIOMDAM_TOKEN", "")
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "sample.txt"), []byte("preview only"), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "not-created")
	var output bytes.Buffer
	if err := importFolder([]string{"--source", source, "--state-dir", state, "--dry-run"}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "1 regular files") {
		t.Fatalf("dry-run report is incomplete: %q", output.String())
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("dry run created checkpoint state")
	}
}

func TestImportRequiresExplicitSourceAndState(t *testing.T) {
	var output bytes.Buffer
	if err := importFolder(nil, &output); err == nil {
		t.Fatal("missing import source and checkpoint were accepted")
	}
	if err := importFolder([]string{"--source", t.TempDir()}, &output); err == nil {
		t.Fatal("missing persistent checkpoint was accepted")
	}
}
