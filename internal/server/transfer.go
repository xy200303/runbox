package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/sdk/go"
)

const transferPrefix = "rbt_"

type transferGrant struct {
	sandbox.TransferRequest
	Subject   string    `json:"subject"`
	Namespace string    `json:"namespace,omitempty"`
	Volume    string    `json:"volume"`
	Parent    string    `json:"parent"`
	ExpiresAt time.Time `json:"expires_at"`
}

func validOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && raw == "https://"+u.Host &&
		!strings.ContainsAny(u.Host, "*,;\\") && !strings.HasSuffix(u.Host, ":")
}

func transferPermission(method string) string {
	switch method {
	case http.MethodPut:
		return auth.Write
	case http.MethodGet:
		return auth.Read
	default:
		return ""
	}
}

func (s *Server) createTransfer(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var req struct {
		sandbox.TransferRequest
		Presign bool `json:"presign"`
	}
	if err := decodeObject(c, &req); err != nil {
		s.fail(c, err)
		return
	}
	if _, err = sandbox.NormalizeRel(req.Path); err != nil {
		s.fail(c, err)
		return
	}
	if req.TTLSeconds == 0 {
		req.TTLSeconds = 60
	}
	permission := transferPermission(req.Method)
	if permission == "" || req.TTLSeconds < 1 || req.TTLSeconds > 300 || req.MaxBytes <= 0 ||
		(req.Origin != "" && !validOrigin(req.Origin)) {
		s.fail(c, sandbox.BadRequest("expected GET or PUT, positive max_bytes, TTL 1..300 seconds and optional HTTPS origin"))
		return
	}
	if req.Method == http.MethodPut && req.MaxBytes > s.cfg.MaxUploadBytes {
		s.fail(c, sandbox.TooLarge("transfer exceeds upload limit"))
		return
	}
	parent := caller(c)
	if parent.Digest == "" || !parent.Has(permission) {
		s.fail(c, sandbox.Forbidden("transfer not permitted"))
		return
	}
	var key string
	if subject, ok := identity.Verified(c.Request.Context()); ok {
		key = subject.Key()
	} else {
		key, err = id.CanonicalKey()
		if err != nil {
			s.fail(c, err)
			return
		}
	}
	now := time.Now().UTC()
	expires := now.Add(time.Duration(req.TTLSeconds) * time.Second)
	if parent.ExpiresAt != nil && parent.ExpiresAt.Before(expires) {
		expires = *parent.ExpiresAt
	}
	grant := transferGrant{TransferRequest: req.TransferRequest, Subject: key, Namespace: id.Namespace, Volume: s.runner.State().VolumeID(), Parent: parent.Digest, ExpiresAt: expires}
	data, err := json.Marshal(grant)
	if err != nil {
		s.fail(c, err)
		return
	}
	raw := transferPrefix + rand.Text() + rand.Text()
	out := sandbox.Transfer{Method: req.Method, Path: req.Path, MaxBytes: req.MaxBytes, ExpiresAt: expires}
	if req.Presign {
		// A public request ID must never work as a bearer credential.
		raw = "url_" + rand.Text()
		out.URL = s.signedPath(raw, grant)
	} else {
		out.Token = raw
	}
	if err = s.cache.Put(c.Request.Context(), cacheKey("transfer", raw), string(data), expires.Sub(now)); err != nil {
		s.fail(c, unavailable())
		return
	}
	writeJSON(c, http.StatusCreated, out)
}

// Preflight authorizes no data. The actual response is readable only at
// the exact origin selected by the issuer. Cookies are never accepted.
func (s *Server) transferPreflight(c *gin.Context) {
	origin := c.GetHeader("Origin")
	method := c.GetHeader("Access-Control-Request-Method")
	if len(c.Request.Header.Values("Origin")) != 1 || !validOrigin(origin) || transferPermission(method) == "" {
		s.fail(c, sandbox.Forbidden("invalid transfer preflight"))
		return
	}
	c.Header("Vary", "Origin, Access-Control-Request-Method, Access-Control-Request-Headers")
	c.Header("Access-Control-Allow-Origin", origin)
	c.Header("Access-Control-Allow-Methods", method)
	c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, Range")
	c.Header("Access-Control-Max-Age", "300")
	c.Status(http.StatusNoContent)
}

// The issuer is the only process serving this volume. A restart invalidates
// outstanding links. Never derive a public endpoint from an incoming Host.
func (s *Server) signedPath(id string, g transferGrant) string {
	q := url.Values{
		"path": {g.Path}, "id": {id},
		"expires": {strconv.FormatInt(g.ExpiresAt.UnixMilli(), 10)},
	}
	q.Set("signature", hex.EncodeToString(s.pathMAC(g.Method, g.Origin, q)))
	return s.cfg.AdvertiseURL + "/v1/path?" + q.Encode()
}

func (s *Server) pathMAC(method, origin string, q url.Values) []byte {
	mac := hmac.New(sha256.New, s.transferKey)
	mac.Write([]byte(method + "\n" + s.cfg.AdvertiseURL + "/v1/path\n" + origin + "\n" + q.Encode()))
	return mac.Sum(nil)
}

// Verify the request before consuming the one-use grant. A CORS preflight
// goes through OPTIONS and never reaches this handler.
func (s *Server) verifyPath(r *http.Request, q url.Values) (string, error) {
	for _, key := range []string{"id", "path", "expires", "signature"} {
		if len(q[key]) != 1 || q.Get(key) == "" {
			return "", sandbox.BadRequest("incomplete or duplicate signed URL parameter")
		}
	}
	if len(q) != 4 || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Origin")) > 1 {
		return "", sandbox.BadRequest("unexpected signed URL parameters or credentials")
	}
	id := q.Get("id")
	sig, err := hex.DecodeString(q.Get("signature"))
	q.Del("signature")
	if err != nil || !strings.HasPrefix(id, "url_") || !hmac.Equal(sig, s.pathMAC(r.Method, r.Header.Get("Origin"), q)) {
		return "", sandbox.Forbidden("invalid URL signature")
	}
	expiry, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil || expiry <= time.Now().UnixMilli() {
		return "", sandbox.Unauthorized("expired URL")
	}
	return id, nil
}

func (s *Server) pathAuth(permission string) gin.HandlerFunc {
	normal := s.requireAuth(permission)
	return func(c *gin.Context) {
		q, err := url.ParseQuery(c.Request.URL.RawQuery)
		fields := strings.Fields(c.GetHeader("Authorization"))
		var raw string
		switch {
		case err != nil:
			err = sandbox.BadRequest("invalid path query")
		case q.Has("signature") || q.Has("expires") || q.Has("id"):
			raw, err = s.verifyPath(c.Request, q)
		case len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") && strings.HasPrefix(fields[1], transferPrefix) && len(c.Request.Header.Values("Authorization")) == 1:
			if len(q) != 1 || len(q["path"]) != 1 {
				err = sandbox.BadRequest("expected exactly one path")
			} else {
				raw = fields[1]
			}
		default:
			normal(c)
			return
		}
		if err == nil {
			err = s.consumeTransfer(c, raw, permission, q.Get("path"))
		}
		if err != nil {
			c.Abort()
			s.fail(c, err)
			return
		}
		c.Next()
	}
}

// Take binds consumption to one request even with concurrent clients.
// A failed or interrupted transfer needs a fresh token.
func (s *Server) consumeTransfer(c *gin.Context, raw, permission, path string) error {
	ctx := c.Request.Context()
	data, err := s.cache.Take(ctx, cacheKey("transfer", raw))
	if err != nil && !errors.Is(err, cache.ErrMiss) {
		return unavailable()
	}
	var g transferGrant
	if err != nil || json.Unmarshal([]byte(data), &g) != nil || !g.ExpiresAt.After(time.Now()) ||
		g.Volume != s.runner.State().VolumeID() || g.MaxBytes <= 0 {
		return sandbox.Unauthorized("invalid, expired or consumed transfer token")
	}
	h := c.Request.Header
	if _, err = sandbox.NormalizeRel(path); err != nil {
		return err
	}
	if c.Request.Method != g.Method || path != g.Path || permission != transferPermission(g.Method) ||
		len(h.Values("Origin")) > 1 || h.Get("Origin") != g.Origin || (g.Origin != "" && !validOrigin(g.Origin)) ||
		len(h.Values("Range")) > 1 || strings.Contains(h.Get("Range"), ",") {
		return sandbox.Forbidden("request outside transfer scope")
	}
	var parent auth.Token
	if s.worker != nil {
		err = s.worker.CheckTransfer(g.Parent, g.Subject, g.Namespace)
		parent = auth.Token{Grant: auth.Grant{Purpose: auth.Business, Permissions: []string{permission}}}
	} else if s.localNode != nil && strings.HasPrefix(g.Parent, "tok_") {
		err = s.localNode.CheckTransfer(ctx, g.Parent, g.Subject, g.Namespace)
		parent = auth.Token{Grant: auth.Grant{Purpose: auth.Business, Permissions: []string{permission}}}
	} else {
		parent, err = s.tokens.Resume(g.Parent, auth.Business)
	}
	if err != nil {
		return err
	}
	if !parent.Has(permission) || !parent.Allows(g.Namespace) {
		return sandbox.Forbidden("transfer no longer permitted")
	}
	ctx, err = identity.WithVerified(ctx, g.Subject, g.Namespace, g.MaxBytes)
	if err != nil {
		return err
	}
	c.Request = c.Request.WithContext(ctx)
	c.Set(tokenKey, parent)
	if _, err = s.identity(c); err != nil {
		return err
	}
	if g.Origin != "" {
		c.Header("Vary", "Origin")
		c.Header("Access-Control-Allow-Origin", g.Origin)
		c.Header("Access-Control-Expose-Headers", "Content-Disposition, Content-Range, Accept-Ranges")
	}
	return nil
}
