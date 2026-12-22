package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// The upstream withholds EOF until the real Runbox destination has received
// bytes. A gateway or SDK that buffers the entire request would deadlock.
func TestHTTPFileRelay(t *testing.T) {
	_, client, _, cfg := newTestServer(t, nil)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			if _, _, err := client.DownloadPathTo(r.Context(), sandbox.Identity{}, "files/stream.bin", w); err != nil {
				t.Error(err)
			}
			return
		}
		if _, err := client.Upload(r.Context(), "files/stream.bin", r.Body, r.ContentLength); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.WriteHeader(201)
	}))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer writer.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", gateway.URL, reader)
	if err != nil {
		t.Fatal(err)
	}
	type response struct {
		res *http.Response
		err error
	}
	done := make(chan response, 1)
	go func() { res, err := gateway.Client().Do(req); done <- response{res, err} }()
	prefix := bytes.Repeat([]byte("12345678"), 32768)
	if _, err := writer.Write(prefix); err != nil {
		t.Fatal(err)
	}
	for {
		matches, err := filepath.Glob(filepath.Join(cfg.Root, "workspaces", "*", "files", ".upload-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) > 0 {
			info, err := os.Stat(matches[0])
			if err == nil && info.Size() > 0 {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("downstream received no bytes before EOF")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := io.WriteString(writer, "last"); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	result.res.Body.Close()
	if result.res.StatusCode != 201 {
		t.Fatal(result.res.StatusCode)
	}
	resp, err := gateway.Client().Get(gateway.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(got, append(prefix, "last"...)) {
		t.Fatalf("round trip: %d bytes, %v", len(got), err)
	}
}
