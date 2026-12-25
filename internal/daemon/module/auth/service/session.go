package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	SessionCookieHTTPS = "__Host-runbox"
	SessionCookieHTTP  = "runbox_session"
	SessionLifetime    = 15 * time.Minute
)

type SessionData struct {
	Parent    string    `json:"parent"`
	CSRF      string    `json:"csrf"`
	ExpiresAt time.Time `json:"expires_at"`
}

type SessionManager struct {
	tokens  contract.Authenticator
	cache   cache.Cache
	tlsCert string
}

func NewSessionManager(tokens contract.Authenticator, ephemeral cache.Cache, tlsCert string) *SessionManager {
	return &SessionManager{tokens: tokens, cache: ephemeral, tlsCert: tlsCert}
}

func sessionCacheKey(prefix, raw string) string {
	b := sha256.Sum256([]byte(raw))
	return prefix + ":" + hex.EncodeToString(b[:])
}

func IsHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	if r.URL != nil && strings.EqualFold(r.URL.Scheme, "https") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Origin")), "https://")
}

func (m *SessionManager) ValidOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if len(origins) == 0 {
		return r.Method == http.MethodGet || r.Method == http.MethodHead
	}
	if len(origins) != 1 || r.Host == "" {
		return false
	}
	if strings.EqualFold(origins[0], "https://"+r.Host) {
		return true
	}
	return m.tlsCert == "" && strings.EqualFold(origins[0], "http://"+r.Host)
}

func (m *SessionManager) CheckLoginLimit(ctx context.Context, r *http.Request, clientIP string) error {
	if !m.ValidOrigin(r) {
		return sandbox.Forbidden("same-origin request required")
	}
	key := sessionCacheKey("login", clientIP) + ":" + strconv.FormatInt(time.Now().Unix()/60, 10)
	n, err := m.cache.Count(ctx, key, 2*time.Minute)
	if err != nil {
		return sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	if n > 10 {
		return sandbox.NewError(429, "login_rate_limited", "too many login attempts")
	}
	if len(r.Header.Values("Authorization")) != 1 {
		return sandbox.Unauthorized("management bearer token required")
	}
	return nil
}

func (m *SessionManager) Create(ctx context.Context, tok contract.Token) (rawCookie string, sess SessionData, maxAge int, err error) {
	now := time.Now().UTC()
	end := now.Add(SessionLifetime)
	if tok.ExpiresAt != nil && tok.ExpiresAt.Before(end) {
		end = *tok.ExpiresAt
	}
	if end.Sub(now) < time.Second {
		return "", SessionData{}, 0, sandbox.Unauthorized("management token is expiring")
	}
	sess = SessionData{Parent: tok.Digest, CSRF: rand.Text() + rand.Text(), ExpiresAt: end}
	data, err := json.Marshal(sess)
	if err != nil {
		return "", SessionData{}, 0, err
	}
	rawCookie = rand.Text() + rand.Text()
	if err := m.cache.Put(ctx, sessionCacheKey("session", rawCookie), string(data), end.Sub(now)); err != nil {
		return "", SessionData{}, 0, sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	return rawCookie, sess, int(end.Sub(now) / time.Second), nil
}

func (m *SessionManager) Verify(r *http.Request) (contract.Token, SessionData, string, error) {
	var sess SessionData
	fail := func(err error) (contract.Token, SessionData, string, error) {
		return contract.Token{}, SessionData{}, "", err
	}
	cookies := r.CookiesNamed(SessionCookieHTTPS)
	if len(cookies) == 0 {
		cookies = r.CookiesNamed(SessionCookieHTTP)
	}
	if len(cookies) != 1 || cookies[0].Value == "" {
		return fail(sandbox.Unauthorized("missing session"))
	}
	if !m.ValidOrigin(r) {
		return fail(sandbox.Forbidden("untrusted Admin origin"))
	}
	key := sessionCacheKey("session", cookies[0].Value)
	raw, err := m.cache.Get(r.Context(), key)
	if err != nil && !errors.Is(err, cache.ErrMiss) {
		return fail(sandbox.NewError(503, "unavailable", "temporary state is unavailable"))
	}
	if err != nil || json.Unmarshal([]byte(raw), &sess) != nil || !sess.ExpiresAt.After(time.Now()) || sess.CSRF == "" {
		return fail(sandbox.Unauthorized("invalid or expired session"))
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		values := r.Header.Values("X-CSRF-Token")
		if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(sess.CSRF)) != 1 {
			return fail(sandbox.Forbidden("invalid CSRF token"))
		}
	}
	t, err := m.tokens.Resume(sess.Parent, contract.Admin)
	if err != nil {
		return fail(err)
	}
	return t, sess, key, nil
}

func (m *SessionManager) Destroy(ctx context.Context, key string) error {
	if _, err := m.cache.Take(ctx, key); err != nil && !errors.Is(err, cache.ErrMiss) {
		return sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	return nil
}
