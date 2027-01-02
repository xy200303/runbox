package service

import (
	"context"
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

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const TransferPrefix = "rbt_"

type TransferGrant struct {
	Admin bool `json:"admin,omitempty"`
	sandbox.TransferRequest
	Subject   string    `json:"subject"`
	Group     string    `json:"group,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
	Volume    string    `json:"volume"`
	Parent    string    `json:"parent"`
	ExpiresAt time.Time `json:"expires_at"`
}

func ValidHTTPSOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && raw == "https://"+u.Host &&
		!strings.ContainsAny(u.Host, "*,;\\") && !strings.HasSuffix(u.Host, ":")
}

func TransferPermission(method string) string {
	switch method {
	case http.MethodPut:
		return authcontract.Write
	case http.MethodGet:
		return authcontract.Read
	default:
		return ""
	}
}

func transferCacheKey(raw string) string {
	b := sha256.Sum256([]byte(raw))
	return "transfer:" + hex.EncodeToString(b[:])
}

func (s *Service) pathMAC(advertiseURL, method, origin string, q url.Values) []byte {
	mac := hmac.New(sha256.New, s.transferKey)
	mac.Write([]byte(method + "\n" + advertiseURL + "/v1/path\n" + origin + "\n" + q.Encode()))
	return mac.Sum(nil)
}

func (s *Service) SignedPath(advertiseURL, id string, g TransferGrant) string {
	q := url.Values{
		"path":    {g.Path},
		"id":      {id},
		"expires": {strconv.FormatInt(g.ExpiresAt.UnixMilli(), 10)},
	}
	q.Set("signature", hex.EncodeToString(s.pathMAC(advertiseURL, g.Method, g.Origin, q)))
	return advertiseURL + "/v1/path?" + q.Encode()
}

func (s *Service) VerifySignedURL(r *http.Request, q url.Values, advertiseURL string) (string, error) {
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
	if err != nil || !strings.HasPrefix(id, "url_") || !hmac.Equal(sig, s.pathMAC(advertiseURL, r.Method, r.Header.Get("Origin"), q)) {
		return "", sandbox.Forbidden("invalid URL signature")
	}
	expiry, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil || expiry <= time.Now().UnixMilli() {
		return "", sandbox.Unauthorized("expired URL")
	}
	return id, nil
}

func (s *Service) IssueTransfer(
	ctx context.Context,
	subjectKey, group, namespace string,
	parent authcontract.Token,
	req sandbox.TransferRequest,
	presign bool,
	advertiseURL string,
) (sandbox.Transfer, error) {
	var out sandbox.Transfer
	if _, err := sandbox.NormalizeRel(req.Path); err != nil {
		return out, err
	}
	if req.TTLSeconds == 0 {
		req.TTLSeconds = 60
	}
	permission := TransferPermission(req.Method)
	if permission == "" || req.TTLSeconds < 1 || req.TTLSeconds > 300 || req.MaxBytes <= 0 ||
		(req.Origin != "" && !ValidHTTPSOrigin(req.Origin)) {
		return out, sandbox.BadRequest("expected GET or PUT, positive max_bytes, TTL 1..300 seconds and optional HTTPS origin")
	}
	maxUpload := s.opts.MaxUploadBytes
	if sp, ok := s.ResolveSpaceSpec(ctx, group, namespace); ok && sp.MaxUploadBytes > 0 {
		maxUpload = sp.MaxUploadBytes
	} else if !parent.IsMaster && parent.MaxUploadBytes > 0 {
		maxUpload = parent.MaxUploadBytes
	}
	if req.Method == http.MethodPut && req.MaxBytes > maxUpload {
		return out, sandbox.TooLarge("transfer exceeds upload limit")
	}
	if parent.Digest == "" || !parent.Has(permission) {
		return out, sandbox.Forbidden("transfer not permitted")
	}
	now := time.Now().UTC()
	expires := now.Add(time.Duration(req.TTLSeconds) * time.Second)
	if parent.ExpiresAt != nil && parent.ExpiresAt.Before(expires) {
		expires = *parent.ExpiresAt
	}
	grant := TransferGrant{
		TransferRequest: req,
		Subject:         subjectKey,
		Group:           group,
		Namespace:       namespace,
		Volume:          s.volumeID,
		Parent:          parent.Digest,
		ExpiresAt:       expires,
	}
	return s.storeTransfer(ctx, grant, presign, advertiseURL)
}

func (s *Service) storeTransfer(ctx context.Context, grant TransferGrant, presign bool, advertiseURL string) (sandbox.Transfer, error) {
	var out sandbox.Transfer
	req, expires := grant.TransferRequest, grant.ExpiresAt
	data, err := json.Marshal(grant)
	if err != nil {
		return out, err
	}
	raw := TransferPrefix + rand.Text() + rand.Text()
	out = sandbox.Transfer{Method: req.Method, Path: req.Path, MaxBytes: req.MaxBytes, ExpiresAt: expires}
	if presign {
		raw = "url_" + rand.Text()
		out.URL = s.SignedPath(advertiseURL, raw, grant)
	} else {
		out.Token = raw
	}
	if err := s.cache.Put(ctx, transferCacheKey(raw), string(data), time.Until(expires)); err != nil {
		return sandbox.Transfer{}, sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	return out, nil
}

func (s *Service) TakeTransfer(ctx context.Context, raw string) (TransferGrant, error) {
	data, err := s.cache.Take(ctx, transferCacheKey(raw))
	if err != nil && !errors.Is(err, cache.ErrMiss) {
		return TransferGrant{}, sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	var g TransferGrant
	if err != nil || json.Unmarshal([]byte(data), &g) != nil || !g.ExpiresAt.After(time.Now()) ||
		g.Volume != s.volumeID || g.MaxBytes <= 0 {
		return TransferGrant{}, sandbox.Unauthorized("invalid, expired or consumed transfer token")
	}
	return g, nil
}
