package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type sessionStore struct {
	mutex   sync.Mutex
	entries map[[32]byte]time.Time
}

func newSessionStore() sessionStore {
	return sessionStore{entries: make(map[[32]byte]time.Time)}
}

func (server *Server) cookieName() string {
	if server.configuration.SecureCookies {
		return "__Host-axiomdam_session"
	}
	return "axiomdam_session"
}

func (server *Server) authenticated(request *http.Request) (bool, bool) {
	if authorization := request.Header.Get("Authorization"); authorization != "" {
		token, found := strings.CutPrefix(authorization, "Bearer ")
		expected := sha256.Sum256([]byte(server.configuration.Token))
		provided := sha256.Sum256([]byte(token))
		return found && subtle.ConstantTimeCompare(expected[:], provided[:]) == 1, true
	}
	cookie, err := request.Cookie(server.cookieName())
	if err != nil || len(cookie.Value) > 128 {
		return false, false
	}
	digest := sha256.Sum256([]byte(cookie.Value))
	server.sessions.mutex.Lock()
	defer server.sessions.mutex.Unlock()
	expires, exists := server.sessions.entries[digest]
	if exists && time.Now().Before(expires) {
		return true, false
	}
	delete(server.sessions.entries, digest)
	return false, false
}

func (server *Server) login(writer http.ResponseWriter, request *http.Request) {
	if origin := request.Header.Get("Origin"); origin != "" && origin != server.configuration.PublicURL {
		problem(writer, http.StatusForbidden, "origin_mismatch", "Request origin is not allowed")
		return
	}
	if !server.loginLimit.allow(server.clientIP(request)) {
		writer.Header().Set("Retry-After", "60")
		problem(writer, http.StatusTooManyRequests, "rate_limited", "Too many sign-in attempts. Try again in a minute")
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	expected := sha256.Sum256([]byte(server.configuration.Token))
	provided := sha256.Sum256([]byte(body.Token))
	if subtle.ConstantTimeCompare(expected[:], provided[:]) != 1 {
		problem(writer, http.StatusUnauthorized, "invalid_token", "The access key is incorrect")
		return
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		server.failure(writer, err)
		return
	}
	value := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(value))
	expires := time.Now().Add(12 * time.Hour)
	server.sessions.mutex.Lock()
	for key, expiration := range server.sessions.entries {
		if time.Now().After(expiration) {
			delete(server.sessions.entries, key)
		}
	}
	if len(server.sessions.entries) >= 256 {
		server.sessions.mutex.Unlock()
		problem(writer, http.StatusTooManyRequests, "session_limit", "Session limit reached. Sign out of an existing session")
		return
	}
	server.sessions.entries[digest] = expires
	server.sessions.mutex.Unlock()
	http.SetCookie(writer, &http.Cookie{Name: server.cookieName(), Value: value, Path: "/",
		HttpOnly: true, Secure: server.configuration.SecureCookies, SameSite: http.SameSiteStrictMode,
		Expires: expires, MaxAge: 12 * 60 * 60})
	server.sessionInfo(writer, request)
}

func (server *Server) sessionInfo(writer http.ResponseWriter, request *http.Request) {
	identity, err := server.catalog.Identity(request.Context())
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, map[string]any{"authenticated": true,
		"max_upload_bytes": server.configuration.MaxUploadBytes, "version": server.configuration.Version, "library_id": identity})
}

func (server *Server) logout(writer http.ResponseWriter, request *http.Request) {
	if cookie, err := request.Cookie(server.cookieName()); err == nil {
		digest := sha256.Sum256([]byte(cookie.Value))
		server.sessions.mutex.Lock()
		delete(server.sessions.entries, digest)
		server.sessions.mutex.Unlock()
	}
	http.SetCookie(writer, &http.Cookie{Name: server.cookieName(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: server.configuration.SecureCookies, SameSite: http.SameSiteStrictMode})
	writer.WriteHeader(http.StatusNoContent)
}

type rateEntry struct {
	start time.Time
	count int
}

type rateLimiter struct {
	mutex   sync.Mutex
	entries map[string]rateEntry
	limit   int
}

func newRateLimiter(limit int) rateLimiter {
	return rateLimiter{entries: make(map[string]rateEntry), limit: limit}
}

func (limiter *rateLimiter) allow(key string) bool {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	now := time.Now()
	entry, exists := limiter.entries[key]
	if !exists && len(limiter.entries) >= 1024 {
		for address, value := range limiter.entries {
			if now.Sub(value.start) >= time.Minute {
				delete(limiter.entries, address)
			}
		}
		if len(limiter.entries) >= 1024 {
			return false
		}
	}
	if now.Sub(entry.start) >= time.Minute {
		entry = rateEntry{start: now}
	}
	entry.count++
	limiter.entries[key] = entry
	return entry.count <= limiter.limit
}

func clientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return request.RemoteAddr
	}
	return host
}

func (server *Server) clientIP(request *http.Request) string {
	if server.configuration.TrustProxyHeaders {
		if address := net.ParseIP(strings.TrimSpace(request.Header.Get("X-Real-IP"))); address != nil {
			return address.String()
		}
	}
	return clientIP(request)
}
