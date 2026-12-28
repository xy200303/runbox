package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (c *Controller) SetAssets(source contract.Source) { c.assets = source }

// Shared serves only the active published manifest and the files referenced by it.
func (c *Controller) Shared(ctx context.Context, id, raw, epoch, name, rev, file string) (contract.Manifest, io.ReadCloser, error) {
	n, err := c.store.GetNode(ctx, id)
	if err != nil || c.assets == nil || raw == "" || subtle.ConstantTimeCompare([]byte(n.Digest), []byte(digest(raw))) != 1 || epoch == "" || n.Epoch != epoch || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) || (n.Status != Checking && n.Status != Ready && n.Status != Draining) {
		return contract.Manifest{}, nil, sandbox.Unauthorized("inactive worker")
	}
	if file == "" {
		m, err := c.assets.Manifest(name, rev)
		return m, nil, err
	}
	body, err := c.assets.OpenFile(name, rev, file)
	return contract.Manifest{}, body, err
}

func (w *Worker) SetAssets(assets contract.Replica, logger *slog.Logger) {
	w.assets = assets
	w.assetLog = logger
}

// Keep heartbeats independent of downloads. A lost connection, superseded
// revision or failed checksum is retried against the next advertised manifest.
func (w *Worker) refreshAssets(ctx context.Context, want map[string]string) {
	if w.assets == nil {
		return
	}
	w.assets.Expect(want)
	if maps.Equal(want, w.assets.Revisions()) || !w.assetSync.CompareAndSwap(false, true) {
		return
	}
	w.reports.Go(func() {
		defer w.assetSync.Store(false)
		syncCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := w.assets.Replicate(syncCtx, want, w.fetchAsset); err != nil && ctx.Err() == nil && w.assetLog != nil {
			w.assetLog.Warn("group file synchronization failed, will retry", "error", err)
		}
	})
}

func (w *Worker) fetchAsset(ctx context.Context, group, revision, file string) (io.ReadCloser, error) {
	q := url.Values{"group": {group}, "revision": {revision}, "file": {file}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.local.Controller+"/cluster/v1/nodes/"+w.local.NodeID+"/shared?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+w.local.NodeToken)
	req.Header.Set("X-Runbox-Epoch", w.local.Epoch)
	client := w.client
	client.Timeout = 0
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, errors.New("controller rejected shared file request")
	}
	return resp.Body, nil
}
