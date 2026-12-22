package server

import (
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

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/sdk/go"
)

const sessionCookie = "__Host-runbox"
const sessionLife = 15 * time.Minute

type adminSession struct {
	Parent    string    `json:"parent"`
	CSRF      string    `json:"csrf"`
	ExpiresAt time.Time `json:"expires_at"`
}

func cacheKey(prefix, raw string) string {
	b := sha256.Sum256([]byte(raw))
	return prefix + ":" + hex.EncodeToString(b[:])
}

func unavailable() error {
	return sandbox.NewError(503, "unavailable", "temporary state is unavailable")
}

func consoleOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if len(origins) == 0 {
		return r.Method == "GET" || r.Method == "HEAD"
	}
	return len(origins) == 1 && r.Host != "" && strings.EqualFold(origins[0], "https://"+r.Host)
}

func (s *Server) loginLimit(c *gin.Context) {
	if !consoleOrigin(c.Request) {
		s.fail(c, sandbox.Forbidden("same-origin HTTPS required"))
		c.Abort()
		return
	}
	key := cacheKey("login", c.ClientIP()) + ":" + strconv.FormatInt(time.Now().Unix()/60, 10)
	n, err := s.cache.Count(c.Request.Context(), key, 2*time.Minute)
	if err != nil {
		s.fail(c, unavailable())
		c.Abort()
		return
	}
	if n > 10 {
		c.Header("Retry-After", "60")
		s.fail(c, sandbox.NewError(429, "login_rate_limited", "too many login attempts"))
		c.Abort()
		return
	}
	if len(c.Request.Header.Values("Authorization")) != 1 {
		s.fail(c, sandbox.Unauthorized("management bearer token required"))
		c.Abort()
	}
}

func (s *Server) sessionResponse(c *gin.Context, t auth.Token, session adminSession) {
	writeJSON(c, http.StatusOK, consoleSessionView{
		Role: s.cfg.Role, Version: s.cfg.Version, GrantExpiresAt: t.ExpiresAt, TokenID: t.ID,
		Permissions: t.Permissions, Namespaces: t.Namespaces, CSRFToken: session.CSRF, ExpiresAt: session.ExpiresAt,
	})
}

func setSession(w http.ResponseWriter, raw string, age int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: raw, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func (s *Server) login(c *gin.Context) {
	token := caller(c)
	now := time.Now().UTC()
	end := now.Add(sessionLife)
	if token.ExpiresAt != nil && token.ExpiresAt.Before(end) {
		end = *token.ExpiresAt
	}
	if end.Sub(now) < time.Second {
		s.fail(c, sandbox.Unauthorized("management token is expiring"))
		return
	}
	session := adminSession{Parent: token.Digest, CSRF: rand.Text() + rand.Text(), ExpiresAt: end}
	data, err := json.Marshal(session)
	if err != nil {
		s.fail(c, err)
		return
	}
	raw := rand.Text() + rand.Text()
	if err = s.cache.Put(c.Request.Context(), cacheKey("session", raw), string(data), end.Sub(now)); err != nil {
		s.fail(c, unavailable())
		return
	}
	setSession(c.Writer, raw, int(end.Sub(now)/time.Second))
	s.sessionResponse(c, token, session)
}

func (s *Server) session(c *gin.Context) (auth.Token, adminSession, string, error) {
	var sess adminSession
	fail := func(err error) (auth.Token, adminSession, string, error) {
		return auth.Token{}, adminSession{}, "", err
	}
	cookies := c.Request.CookiesNamed(sessionCookie)
	if len(cookies) != 1 || cookies[0].Value == "" {
		return fail(sandbox.Unauthorized("missing session"))
	}
	if !consoleOrigin(c.Request) {
		return fail(sandbox.Forbidden("untrusted console origin"))
	}
	key := cacheKey("session", cookies[0].Value)
	raw, err := s.cache.Get(c.Request.Context(), key)
	if err != nil && !errors.Is(err, cache.ErrMiss) {
		return fail(unavailable())
	}
	if err != nil || json.Unmarshal([]byte(raw), &sess) != nil || !sess.ExpiresAt.After(time.Now()) || sess.CSRF == "" {
		return fail(sandbox.Unauthorized("invalid or expired session"))
	}
	if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
		values := c.Request.Header.Values("X-CSRF-Token")
		if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(sess.CSRF)) != 1 {
			return fail(sandbox.Forbidden("invalid CSRF token"))
		}
	}
	t, err := s.tokens.Resume(sess.Parent, auth.Admin)
	if err != nil {
		return fail(err)
	}
	return t, sess, key, nil
}

func (s *Server) currentSession(c *gin.Context) {
	token, sess, _, err := s.session(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	s.sessionResponse(c, token, sess)
}

func (s *Server) logout(c *gin.Context) {
	_, _, key, err := s.session(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	if _, err = s.cache.Take(c.Request.Context(), key); err != nil && !errors.Is(err, cache.ErrMiss) {
		s.fail(c, unavailable())
		return
	}
	setSession(c.Writer, "", -1)
	c.Status(http.StatusNoContent)
}
