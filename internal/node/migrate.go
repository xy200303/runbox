package node

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/internal/scheduler"
	"github.com/xy200303/runbox/sdk/go"
)

// MigrateWorkspaces streams one or all assigned workspaces directly from
// sourceNodeID to a ready destination host and atomically updates placement.
func (c *Controller) MigrateWorkspaces(ctx context.Context, sourceNodeID string, req sandbox.WorkspaceMigration, actor, requestID string) (sandbox.WorkspaceMigrationResult, error) {
	var res sandbox.WorkspaceMigrationResult
	db := c.db.WithContext(ctx)

	var src Node
	if err := db.First(&src, "id = ?", sourceNodeID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return res, sandbox.NotFound("source node not found")
		}
		return res, err
	}
	if req.IdentityHash != "" && !sandbox.ValidKey(req.IdentityHash) {
		return res, sandbox.BadRequest("invalid identity_hash")
	}
	if req.Namespace != "" && !sandbox.ValidNamespace(req.Namespace) {
		return res, sandbox.BadRequest("invalid namespace")
	}

	targetID := strings.TrimSpace(req.TargetNodeID)
	if targetID == "" {
		nodes, err := c.Nodes(ctx)
		if err != nil {
			return res, err
		}
		candidates := make([]sandbox.NodeStatus, 0, len(nodes))
		for _, n := range nodes {
			if n.ID != sourceNodeID {
				candidates = append(candidates, n)
			}
		}
		chosen, ok := scheduler.Choose(candidates, nil)
		if !ok {
			return res, sandbox.NewError(http.StatusServiceUnavailable, "no_target_node", "no ready destination host available")
		}
		targetID = chosen.ID
	}
	if targetID == sourceNodeID {
		return res, sandbox.BadRequest("target node must differ from source node")
	}

	var dst Node
	if err := db.First(&dst, "id = ?", targetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return res, sandbox.NotFound("target node not found")
		}
		return res, err
	}
	if dst.Status != Ready || dst.LeaseUntil == nil || !dst.LeaseUntil.After(time.Now()) {
		return res, sandbox.Conflict("target_not_ready", "target host must be ready with an active lease")
	}

	query := db.Where("node_id = ?", sourceNodeID)
	if req.IdentityHash != "" {
		query = query.Where("subject = ?", req.IdentityHash)
	}
	if req.Namespace != "" {
		query = query.Where("namespace = ?", req.Namespace)
	}
	var list []Assignment
	if err := query.Order("created_at").Find(&list).Error; err != nil {
		return res, err
	}
	res.SourceNodeID = sourceNodeID
	res.TargetNodeID = dst.ID
	if len(list) == 0 {
		if req.IdentityHash != "" {
			return res, sandbox.NotFound("workspace assignment not found on source node")
		}
		return res, nil
	}

	signing := c.signer.Load()
	for _, a := range list {
		importTok, err := c.mintImportToken(signing, dst, a.Subject, a.Namespace, actor)
		if err != nil {
			return res, err
		}
		moveCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		report, err := c.request(moveCtx, src.ID, src.Epoch, Probe{
			Kind: "migrate",
			Migrate: &MigrateOrder{
				Subject:        a.Subject,
				Namespace:      a.Namespace,
				TargetEndpoint: dst.Endpoint,
				ImportToken:    importTok,
			},
		})
		cancel()
		if err != nil {
			if report.Error != "" {
				return res, sandbox.Conflict("migration_failed", report.Error)
			}
			return res, err
		}
		// If Missing==true, the identity was assigned in metadata before any file was created on disk;
		// updating the placement metadata alone completes the move cleanly.
		err = db.Transaction(func(tx *gorm.DB) error {
			var cur Assignment
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&cur, "subject = ?", a.Subject).Error; err != nil {
				return err
			}
			if cur.NodeID != src.ID {
				return nil
			}
			cur.NodeID = dst.ID
			cur.Epoch = dst.Epoch
			cur.Receipt = ""
			cur.Delivery = rand.Text()
			cur.PolicyFailed = false
			if err := tx.Save(&cur).Error; err != nil {
				return err
			}
			ev := audit.Event{
				Actor:     actor,
				RequestID: requestID,
				Action:    "workspace.migrate",
				Target:    a.Subject,
				Changes:   fmt.Sprintf("from=%s to=%s bytes=%d", src.ID, dst.ID, report.MigratedBytes),
			}
			if a.Namespace != "" {
				ev.Namespaces = []string{a.Namespace}
			}
			return audit.Record(tx, ev)
		})
		if err != nil {
			return res, err
		}
		c.wake(dst.ID)
		res.Moved++
		res.Bytes += report.MigratedBytes
	}
	return res, nil
}

func (c *Controller) mintImportToken(signing *signingKeys, dst Node, subject, namespace, actor string) (string, error) {
	now := time.Now().UTC().Truncate(time.Second)
	payload := claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    c.id,
			Subject:   subject,
			Audience:  jwt.ClaimStrings{dst.ID},
			ID:        rand.Text(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(2 * time.Minute)),
		},
		Purpose:   "workspace_import",
		Parent:    actor,
		Namespace: namespace,
		Epoch:     dst.Epoch,
		Volume:    dst.VolumeID,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, payload)
	tok.Header["typ"] = "runbox-access+jwt"
	tok.Header["kid"] = signing.id
	return tok.SignedString(signing.key)
}

func streamWorkspaceOut(ctx context.Context, client http.Client, r *runner.Runner, p PoolBridge, order MigrateOrder) (int64, error) {
	if p != nil {
		if err := p.EvictIdentity(ctx, order.Subject, 0, false); err != nil {
			return 0, err
		}
	}
	pr, pw := io.Pipe()
	type exportOutcome struct {
		bytes  int64
		commit func() error
		err    error
	}
	expCh := make(chan exportOutcome, 1)
	go func() {
		n, commit, err := r.ExportWorkspaceTar(ctx, order.Subject, pw)
		if err != nil {
			_ = pw.CloseWithError(err)
			expCh <- exportOutcome{err: err}
			return
		}
		_ = pw.Close()
		expCh <- exportOutcome{bytes: n, commit: commit}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(order.TargetEndpoint, "/")+"/cluster/v1/workspaces/import", pr)
	if err != nil {
		_ = pr.Close()
		out := <-expCh
		if out.commit != nil {
			r.AbortExport(order.Subject)
		}
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+order.ImportToken)
	req.Header.Set("Content-Type", "application/gzip")

	transferClient := client
	transferClient.Timeout = 2 * time.Minute
	resp, doErr := transferClient.Do(req)
	out := <-expCh
	if out.err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return 0, out.err
	}
	if doErr != nil {
		r.AbortExport(order.Subject)
		return 0, doErr
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var apiErr sandbox.Error
		_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&apiErr)
		r.AbortExport(order.Subject)
		if apiErr.Message != "" {
			return 0, &apiErr
		}
		return 0, fmt.Errorf("destination host returned HTTP %d", resp.StatusCode)
	}
	if out.commit != nil {
		if err := out.commit(); err != nil {
			return out.bytes, err
		}
	}
	return out.bytes, nil
}
