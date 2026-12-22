package server

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func TestBatchUploadAndArchive(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()

	uploaded, err := client.UploadBatch(ctx, []sandbox.FileUpload{
		{Path: "a/alpha.txt", Reader: strings.NewReader("alpha")},
		{Path: "b/alpha.txt", Reader: strings.NewReader("beta")},
	})
	if err != nil {
		t.Fatalf("batch upload: %v", err)
	}
	if len(uploaded) != 2 || uploaded[0].Size != 5 || uploaded[1].Size != 4 {
		t.Fatalf("unexpected batch upload: %+v", uploaded)
	}

	for name, content := range map[string]string{"out/a.txt": "alpha", "out/b.txt": "beta"} {
		if _, err := client.Run(ctx, sandbox.ExecRequest{
			Command: writeCommand(name, content),
			Timeout: 5 * time.Second,
		}); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	var archive bytes.Buffer
	if _, err := client.DownloadArchive(ctx, sandbox.Identity{}, []string{"out"}, &archive); err != nil {
		t.Fatalf("archive: %v", err)
	}
	entries := map[string]string{}
	reader := tar.NewReader(&archive)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		data, _ := io.ReadAll(reader)
		entries[header.Name] = string(data)
	}
	if len(entries) != 2 || strings.TrimSpace(entries["out/a.txt"]) != "alpha" || strings.TrimSpace(entries["out/b.txt"]) != "beta" {
		t.Fatalf("unexpected archive: %+v", entries)
	}

	bob := client.WithIdentity(sandbox.NewIdentity("bob"))
	_, err = bob.DownloadArchive(ctx, sandbox.Identity{}, []string{"out"}, io.Discard)
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		t.Fatalf("cross-identity archive error: %v", err)
	}
}

func TestArchiveRejectsTooManyPaths(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	if _, err := client.Run(context.Background(), sandbox.ExecRequest{
		Command: writeCommand("out/a.txt", "a"), Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatalf("prepare: %v", err)
	}

	paths := make([]string, 0, 1001)
	for i := 0; i < 1001; i++ {
		paths = append(paths, "path=out/a.txt")
	}
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/archive?"+strings.Join(paths, "&"), nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("X-Runbox-Identity", "alice")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", response.StatusCode)
	}
}

func TestArchiveHonorsAdvertisedLimits(t *testing.T) {
	_, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.MaxBatchFiles = 1
		cfg.MaxBatchBytes = 4
	})
	ctx := context.Background()
	caps, err := client.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if caps.Limits.MaxBatchFiles != 1 || caps.Limits.MaxBatchBytes != 4 {
		t.Fatalf("limits: %+v", caps.Limits)
	}
	for name, contents := range map[string]string{"a": "ab", "b": "cd", "exact": "1234", "large": "12345"} {
		if _, err := client.Upload(ctx, "files/"+name, strings.NewReader(contents), int64(len(contents))); err != nil {
			t.Fatal(err)
		}
	}
	for _, paths := range [][]string{{"files/a", "files/b"}, {"files/large"}, {"files"}} {
		_, err := client.DownloadArchive(ctx, sandbox.Identity{}, paths, io.Discard)
		var apiErr *sandbox.Error
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Fatalf("%v: expected HTTP 400, got %v", paths, err)
		}
	}
	if _, err := client.DownloadArchive(ctx, sandbox.Identity{}, []string{"files/exact"}, io.Discard); err != nil {
		t.Fatalf("at limit: %v", err)
	}
}
