package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

func TestInitializeProtectsCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	var output bytes.Buffer
	if err := initialize([]string{"--path", path, "--port", "8188"}, &output); err != nil {
		t.Fatal(err)
	}
	values, err := godotenv.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(values["AXIOMDAM_TOKEN"]) < 32 || values["AXIOMDAM_TOKEN"] == values["POSTGRES_PASSWORD"] || values["AXIOMDAM_PUBLIC_URL"] != "http://localhost:8188" {
		t.Fatal("invalid generated credentials or ports")
	}
	if strings.Contains(output.String(), values["AXIOMDAM_TOKEN"]) || strings.Contains(output.String(), values["POSTGRES_PASSWORD"]) {
		t.Fatal("credentials leaked to stdout")
	}
	stat, err := os.Stat(path)
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("configuration permissions are not private")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := initialize([]string{"--path", path}, &output); err == nil {
		t.Fatal("existing credentials were overwritten")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing configuration changed")
	}
}

func TestCLICommands(t *testing.T) {
	var output bytes.Buffer
	if err := run([]string{"version"}, &output); err != nil || !strings.Contains(output.String(), version) {
		t.Fatal("version command failed")
	}
	if err := initialize([]string{"--port", "0"}, &output); err == nil {
		t.Fatal("invalid port accepted")
	}
	if err := run([]string{"unknown"}, &output); err == nil {
		t.Fatal("unknown command accepted")
	}
}
