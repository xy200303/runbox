package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xy200303/runbox/sdk/go"
)

func TestPresignedTransfer(t *testing.T) {
	_, client, _, cfg := newTestServer(t, nil)
	const origin = "https://app.example"
	const path = "docs/测试 +&%.txt"
	sign := func(method string, limit int64) string {
		t.Helper()
		link, err := client.Presign(t.Context(), sandbox.TransferRequest{Method: method, Path: path, MaxBytes: limit, Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(link, cfg.Token) || strings.Contains(link, "alice") || strings.Contains(link, transferPrefix) {
			t.Fatal("unexpected credentials in URL")
		}
		return link
	}
	send := func(method, link, source, body string, status int, headers ...string) string {
		t.Helper()
		req, err := http.NewRequest(method, link, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", source)
		if method == "PUT" {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		for i := 0; i < len(headers); i += 2 {
			req.Header.Add(headers[i], headers[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s: got %d, want %d: %s %v", method, res.StatusCode, status, b, err)
		}
		if status < 300 && res.Header.Get("Access-Control-Allow-Origin") != origin {
			t.Fatal("missing browser origin")
		}
		return string(b)
	}
	put := sign("PUT", 5)
	send("OPTIONS", put, origin, "", 204, "Access-Control-Request-Method", "PUT")
	send("PUT", put, origin, "hello", 201)
	send("PUT", put, origin, "hello", 401)
	link := sign("GET", 5)
	send("GET", link, origin, "", 400, "Authorization", "Bearer "+cfg.Token)
	send("GET", link+"&path=a", origin, "", 400)
	send("GET", link, "https://other.example", "", 403)
	send("PUT", link, origin, "hello", 403)
	for _, field := range []string{"path", "expires", "signature", "id"} {
		u, _ := url.Parse(link)
		q := u.Query()
		q.Set(field, q.Get(field)+"00")
		u.RawQuery = q.Encode()
		send("GET", u.String(), origin, "", 403)
	}
	if send("GET", link, origin, "", 200) != "hello" {
		t.Fatal("content mismatch")
	}
	send("GET", link, origin, "", 401)
	send("PUT", sign("PUT", 2), origin, "long", 413)
	send("GET", sign("GET", 2), origin, "", 413)
}
