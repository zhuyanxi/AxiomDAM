package cloudsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"
)

var bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func DefaultSettings() Settings {
	return Settings{Prefix: "axiomdam"}
}

func (settings Settings) Validate() (Settings, error) {
	settings.Bucket = strings.TrimSpace(settings.Bucket)
	settings.Region = strings.TrimSpace(settings.Region)
	settings.Endpoint = strings.TrimSpace(settings.Endpoint)
	settings.Profile = strings.TrimSpace(settings.Profile)
	settings.Prefix = strings.Trim(strings.TrimSpace(settings.Prefix), "/")
	if settings.Prefix == "" {
		settings.Prefix = "axiomdam"
	}
	if !settings.Enabled {
		return settings, nil
	}
	if settings.Endpoint != "" {
		endpoint, err := normalizeEndpoint(settings.Endpoint)
		if err != nil {
			return Settings{}, err
		}
		settings.Endpoint = endpoint
	}
	if !bucketNamePattern.MatchString(settings.Bucket) || strings.Contains(settings.Bucket, "..") || strings.Contains(settings.Bucket, ".-") || strings.Contains(settings.Bucket, "-.") {
		return Settings{}, errors.New("enter a valid AWS S3 bucket name")
	}
	if settings.Region == "" || len(settings.Region) > 64 {
		return Settings{}, errors.New("S3 signing region is required")
	}
	if len(settings.Profile) > 128 {
		return Settings{}, errors.New("AWS profile name is too long")
	}
	if len(settings.Prefix) > 512 || strings.Contains(settings.Prefix, "..") {
		return Settings{}, errors.New("S3 prefix is invalid")
	}
	for _, value := range settings.Prefix {
		if unicode.IsControl(value) || value == '\\' {
			return Settings{}, errors.New("S3 prefix contains an invalid character")
		}
	}
	return settings, nil
}

func normalizeEndpoint(endpoint string) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", errors.New("enter an S3 endpoint URL without credentials, path, query, or fragment")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("S3 endpoint must use HTTPS")
	}
	if parsed.Scheme == "http" {
		host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("HTTP S3 endpoints are allowed only on localhost; use HTTPS for remote endpoints")
		}
	}
	parsed.Path = ""
	parsed.RawPath = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

func (settings Settings) Scope() string {
	values := []string{settings.Bucket, settings.Region}
	if settings.Endpoint != "" {
		values = append(values, settings.Endpoint)
	}
	values = append(values, settings.Prefix)
	value := strings.Join(values, "\n")
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func LoadSettings(path string) (Settings, error) {
	settings := DefaultSettings()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return Settings{}, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return Settings{}, errors.New("local cloud sync settings are invalid")
	}
	return settings.Validate()
}

func SaveSettings(path string, settings Settings) error {
	validated, err := settings.Validate()
	if err != nil {
		return err
	}
	return writePrivateJSON(path, validated)
}

func writePrivateJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".cloud-sync-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func loadState(path string) (SyncState, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return SyncState{}, nil
	}
	if err != nil {
		return SyncState{}, err
	}
	var state SyncState
	if err := json.Unmarshal(data, &state); err != nil {
		return SyncState{}, fmt.Errorf("local cloud sync state is invalid: %w", err)
	}
	return state, nil
}

func saveState(path string, state SyncState) error {
	return writePrivateJSON(path, state)
}

func saveRemoteObject(ctx context.Context, reader io.Reader, writer io.Writer) error {
	_, err := io.Copy(writer, reader)
	if err != nil {
		return err
	}
	return ctx.Err()
}
