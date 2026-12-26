package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	SessionCookieHTTPS = "__Host-runbox"
	SessionCookieHTTP  = "runbox_session"
	SessionLifetime    = 15 * time.Minute
	sessionJWTType     = "runbox-admin+jwt"
)

type SessionData struct {
	TokenID   string    `json:"token_id"`
	CSRF      string    `json:"csrf"`
	JTI       string    `json:"jti"`
	ExpiresAt time.Time `json:"expires_at"`
}

type adminSessionClaims struct {
	jwt.RegisteredClaims
	CSRF string `json:"csrf"`
}

type SessionManager struct {
	tokens     contract.Authenticator
	cache      cache.Cache
	tlsCert    string
	signingKey []byte
}

func NewSessionManager(tokens contract.Authenticator, ephemeral cache.Cache, tlsCert string) *SessionManager {
	var key []byte
	if ephemeral != nil {
		if existing, err := ephemeral.Get(context.Background(), "session_jwt_key:v1"); err == nil {
			if decoded, dErr := hex.DecodeString(existing); dErr == nil && len(decoded) == 32 {
				key = decoded
			}
		}
	}
	if len(key) != 32 {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
		if ephemeral != nil {
			_ = ephemeral.Put(context.Background(), "session_jwt_key:v1", hex.EncodeToString(key), 30*24*time.Hour)
		}
	}
	return &SessionManager{
		tokens:     tokens,
		cache:      ephemeral,
		tlsCert:    tlsCert,
		signingKey: key,
	}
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

// Create issues a short-lived signed HS256 JWT stored in an HttpOnly cookie.
// Subsequent console API requests verify the JWT signature and in-memory token state without hitting SQLite/PostgreSQL.
func (m *SessionManager) Create(_ context.Context, tok contract.Token) (rawCookie string, sess SessionData, maxAge int, err error) {
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(SessionLifetime)
	if tok.ExpiresAt != nil && tok.ExpiresAt.Before(end) {
		end = tok.ExpiresAt.UTC()
	}
	if tok.GraceUntil != nil && tok.GraceUntil.Before(end) {
		end = tok.GraceUntil.UTC()
	}
	if end.Sub(now) < time.Second {
		return "", SessionData{}, 0, sandbox.Unauthorized("management token is expiring")
	}
	jti := rand.Text()
	csrf := rand.Text() + rand.Text()
	claims := adminSessionClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   tok.ID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(end),
		},
		CSRF: csrf,
	}
	jwtTok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	jwtTok.Header["typ"] = sessionJWTType
	rawCookie, err = jwtTok.SignedString(m.signingKey)
	if err != nil {
		return "", SessionData{}, 0, err
	}
	sess = SessionData{
		TokenID:   tok.ID,
		CSRF:      csrf,
		JTI:       jti,
		ExpiresAt: end,
	}
	return rawCookie, sess, int(end.Sub(now) / time.Second), nil
}

func (m *SessionManager) Verify(r *http.Request) (contract.Token, SessionData, string, error) {
	fail := func(err error) (contract.Token, SessionData, string, error) {
		return contract.Token{}, SessionData{}, "", err
	}
	cookies := r.CookiesNamed(SessionCookieHTTPS)
	if len(cookies) == 0 {
		cookies = r.CookiesNamed(SessionCookieHTTP)
	}
	if len(cookies) != 1 || cookies[0].Value == "" || len(cookies[0].Value) > 4096 {
		return fail(sandbox.Unauthorized("missing session"))
	}
	if !m.ValidOrigin(r) {
		return fail(sandbox.Forbidden("untrusted Admin origin"))
	}

	var claims adminSessionClaims
	parsed, err := jwt.ParseWithClaims(cookies[0].Value, &claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 || t.Header["typ"] != sessionJWTType {
			return nil, sandbox.Unauthorized("invalid session token")
		}
		return m.signingKey, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil || !parsed.Valid || claims.Subject == "" || claims.ID == "" || claims.CSRF == "" || claims.ExpiresAt == nil {
		return fail(sandbox.Unauthorized("invalid or expired session"))
	}

	revKey := sessionCacheKey("session_revoked", claims.ID)
	if m.cache != nil {
		if val, gErr := m.cache.Get(r.Context(), revKey); gErr == nil && val != "" {
			return fail(sandbox.Unauthorized("session logged out"))
		} else if gErr != nil && !errors.Is(gErr, cache.ErrMiss) {
			return fail(sandbox.NewError(503, "unavailable", "temporary state is unavailable"))
		}
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		values := r.Header.Values("X-CSRF-Token")
		if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(claims.CSRF)) != 1 {
			return fail(sandbox.Forbidden("invalid CSRF token"))
		}
	}

	t, err := m.tokens.ResumeByID(claims.Subject, contract.Admin)
	if err != nil {
		return fail(err)
	}
	sess := SessionData{
		TokenID:   claims.Subject,
		CSRF:      claims.CSRF,
		JTI:       claims.ID,
		ExpiresAt: claims.ExpiresAt.Time,
	}
	return t, sess, revKey, nil
}

func (m *SessionManager) Destroy(ctx context.Context, revKey string) error {
	if m.cache == nil || revKey == "" {
		return nil
	}
	if err := m.cache.Put(ctx, revKey, "1", SessionLifetime+time.Minute); err != nil {
		return sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	return nil
}
