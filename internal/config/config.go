package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	Addr              string
	DatabaseURL       string
	DataDir           string
	PublicURL         string
	Token             string
	MaxUploadBytes    int64
	SecureCookies     bool
	TrustProxyHeaders bool
	Version           string
}

func Load(version string) (Config, error) {
	configuration := Config{
		Addr:        value("AXIOMDAM_ADDR", "127.0.0.1:8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		PublicURL:   strings.TrimRight(value("AXIOMDAM_PUBLIC_URL", "http://localhost:8080"), "/"),
		Token:       os.Getenv("AXIOMDAM_TOKEN"),
		Version:     version,
	}
	if len(configuration.Token) < 32 {
		return Config{}, errors.New("AXIOMDAM_TOKEN must contain at least 32 characters; run axiomdam init to generate credentials")
	}
	if configuration.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if _, _, err := net.SplitHostPort(configuration.Addr); err != nil {
		return Config{}, errors.New("AXIOMDAM_ADDR must be a host:port address")
	}
	publicURL, err := url.Parse(configuration.PublicURL)
	if err != nil || publicURL.Host == "" || publicURL.User != nil || publicURL.RawQuery != "" || publicURL.Fragment != "" || publicURL.Path != "" {
		return Config{}, errors.New("AXIOMDAM_PUBLIC_URL must be an absolute origin without path, credentials, query or fragment")
	}
	host := publicURL.Hostname()
	ip := net.ParseIP(host)
	loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
	if publicURL.Scheme != "https" && !(publicURL.Scheme == "http" && loopback) {
		return Config{}, errors.New("AXIOMDAM_PUBLIC_URL must use HTTPS, except on localhost")
	}
	configuration.SecureCookies = publicURL.Scheme == "https"
	configuration.TrustProxyHeaders, err = strconv.ParseBool(value("AXIOMDAM_TRUST_PROXY_HEADERS", "false"))
	if err != nil {
		return Config{}, errors.New("AXIOMDAM_TRUST_PROXY_HEADERS must be true or false")
	}
	configuration.DataDir, err = filepath.Abs(value("AXIOMDAM_DATA_DIR", "./data"))
	if err != nil {
		return Config{}, err
	}
	megabytes, err := strconv.ParseInt(value("AXIOMDAM_MAX_UPLOAD_MB", "512"), 10, 64)
	if err != nil || megabytes < 1 || megabytes > 2048 {
		return Config{}, errors.New("AXIOMDAM_MAX_UPLOAD_MB must be between 1 and 2048")
	}
	configuration.MaxUploadBytes = megabytes << 20
	return configuration, nil
}

func value(name, fallback string) string {
	if result := os.Getenv(name); result != "" {
		return result
	}
	return fallback
}
