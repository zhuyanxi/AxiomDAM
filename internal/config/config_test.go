package config

import (
	"strings"
	"testing"
)

func TestReleaseConfiguration(t *testing.T) {
	t.Setenv("AXIOMDAM_TOKEN", strings.Repeat("a", 48))
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("AXIOMDAM_PUBLIC_URL", "https://assets.example.com")
	configuration, err := Load("test")
	if err != nil || !configuration.SecureCookies || configuration.TrustProxyHeaders || configuration.MaxUploadBytes != 512<<20 {
		t.Fatalf("valid production configuration rejected: %+v %v", configuration, err)
	}
	t.Setenv("AXIOMDAM_TRUST_PROXY_HEADERS", "true")
	configuration, err = Load("test")
	if err != nil || !configuration.TrustProxyHeaders {
		t.Fatalf("trusted proxy configuration rejected: %+v %v", configuration, err)
	}
	t.Setenv("AXIOMDAM_TRUST_PROXY_HEADERS", "maybe")
	if _, err := Load("test"); err == nil {
		t.Fatal("invalid trusted proxy configuration accepted")
	}
	t.Setenv("AXIOMDAM_TRUST_PROXY_HEADERS", "false")
	t.Setenv("AXIOMDAM_MIN_FREE_MB", "32")
	if _, err := Load("test"); err == nil {
		t.Fatal("unsafe storage reserve accepted")
	}
	t.Setenv("AXIOMDAM_MIN_FREE_MB", "1024")
	t.Setenv("AXIOMDAM_STORAGE_WARN_PERCENT", "101")
	if _, err := Load("test"); err == nil {
		t.Fatal("invalid storage threshold accepted")
	}
	t.Setenv("AXIOMDAM_STORAGE_WARN_PERCENT", "85")
	for _, origin := range []string{"http://assets.example.com", "https://assets.example.com/path", "https://user:password@assets.example.com", "javascript:alert(1)"} {
		t.Setenv("AXIOMDAM_PUBLIC_URL", origin)
		if _, err := Load("test"); err == nil {
			t.Fatalf("accepted unsafe public origin %q", origin)
		}
	}
	t.Setenv("AXIOMDAM_PUBLIC_URL", "http://localhost:8080")
	if configuration, err := Load("test"); err != nil || configuration.SecureCookies {
		t.Fatalf("localhost setup failed: %v", err)
	}
	t.Setenv("AXIOMDAM_TOKEN", "short")
	if _, err := Load("test"); err == nil {
		t.Fatal("weak default credentials accepted")
	}
}
