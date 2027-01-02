package service

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (c *Controller) MigrateWorkspaces(ctx context.Context, sourceNodeID string, req sandbox.WorkspaceMigration, actor, requestID string) (sandbox.WorkspaceMigrationResult, error) {
	var res sandbox.WorkspaceMigrationResult
	src, err := c.store.GetNode(ctx, sourceNodeID)
	if err != nil {
		if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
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
		chosen, ok := Choose(candidates, nil)
		if !ok {
			return res, sandbox.NewError(http.StatusServiceUnavailable, "no_target_node", "no ready destination host available")
		}
		targetID = chosen.ID
	}
	if targetID == sourceNodeID {
		return res, sandbox.BadRequest("target node must differ from source node")
	}
	dst, err := c.store.GetNode(ctx, targetID)
	if err != nil {
		if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
			return res, sandbox.NotFound("target node not found")
		}
		return res, err
	}
	if dst.Status != Ready || dst.LeaseUntil == nil || !dst.LeaseUntil.After(time.Now()) {
		return res, sandbox.Conflict("target_not_ready", "target host must be ready with an active lease")
	}

	list, err := c.store.ListNodeAssignments(ctx, sourceNodeID, req.IdentityHash, req.Namespace)
	if err != nil {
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
		x := Migration{Subject: a.Subject, ID: rand.Text(), Source: src.ID, SourceEpoch: src.Epoch, Target: dst.ID, TargetEpoch: dst.Epoch, Phase: Copying, Deadline: time.Now().Add(2 * time.Minute)}
		tok, err := c.mintImportToken(signing, dst, a, x.ID, actor)
		if err != nil {
			return res, err
		}
		if err := c.store.StartMigration(ctx, x); err != nil {
			return res, err
		}
		stream, cancel := context.WithDeadline(ctx, x.Deadline)
		report, err := c.moveProbe(stream, x, "migrate", dst.Endpoint, tok)
		cancel()
		if err == nil {
			x.Phase = Committed
			err = c.store.DecideMigration(ctx, x, actor, requestID, report.MigratedBytes)
		}
		// The client may already have gone away. Only a durable decision
		// authorizes cleanup, even when the commit response itself was lost.
		finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		if err != nil {
			x.Phase = Aborting
			if abortErr := c.store.DecideMigration(finish, x, "", "", 0); abortErr == nil {
				_ = c.finishMigration(finish, x)
			}
			stop()
			return res, err
		}
		c.wake(dst.ID)
		err = c.finishMigration(finish, x)
		stop()
		if err != nil {
			return res, sandbox.Conflict("migration_pending", "ownership changed; activation or cleanup will be retried")
		}
		res.Moved++
		res.Bytes += report.MigratedBytes
	}
	return res, nil
}

func (c *Controller) moveProbe(ctx context.Context, x Migration, kind, endpoint, token string) (dto.Report, error) {
	id, epoch := x.Source, x.SourceEpoch
	if kind == "activate" || kind == "discard" {
		id, epoch = x.Target, x.TargetEpoch
	}
	if kind == "discard" {
		kind = "abort"
	}
	report, err := c.request(ctx, id, epoch, dto.Probe{Kind: kind, Migrate: &dto.MigrateOrder{ID: x.ID, Subject: x.Subject, TargetEndpoint: endpoint, ImportToken: token}})
	if report.Missing || report.Failed {
		msg := report.Error
		if msg == "" {
			msg = "workspace missing or unavailable"
		}
		return report, sandbox.Conflict("migration_failed", msg)
	}
	return report, err
}

func (c *Controller) finishMigration(ctx context.Context, x Migration) error {
	switch x.Phase {
	case Committed:
		if _, err := c.moveProbe(ctx, x, "activate", "", ""); err != nil {
			return err
		}
		if _, err := c.moveProbe(ctx, x, "retire", "", ""); err != nil {
			return err
		}
	case Aborting:
		_, srcErr := c.moveProbe(ctx, x, "abort", "", "")
		_, dstErr := c.moveProbe(ctx, x, "discard", "", "")
		if err := errors.Join(srcErr, dstErr); err != nil {
			return err
		}
	default:
		return errors.New("migration has no decision")
	}
	return c.store.ForgetMigration(ctx, x)
}

// RecoverMigrations resolves abandoned copies and retries interrupted decisions.
func (c *Controller) RecoverMigrations(ctx context.Context) error {
	rows, err := c.store.PendingMigrations(ctx, time.Now())
	if err != nil {
		return err
	}
	var failures []error
	for _, x := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if x.Phase == Copying {
			x.Phase = Aborting
			if err := c.store.DecideMigration(ctx, x, "", "", 0); err != nil {
				failures = append(failures, err)
				continue
			}
		}
		retry, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := c.finishMigration(retry, x)
		cancel()
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (c *Controller) mintImportToken(signing *signingKeys, dst NodeMeta, a Assignment, id, actor string) (string, error) {
	now := time.Now().UTC().Truncate(time.Second)
	payload := claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    c.id,
			Subject:   a.Subject,
			Audience:  jwt.ClaimStrings{dst.ID},
			ID:        id,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(2 * time.Minute)),
		},
		Purpose:   "workspace_import",
		Parent:    actor,
		Namespace: a.Namespace, Group: a.Group,
		Epoch:  dst.Epoch,
		Volume: dst.VolumeID,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, payload)
	tok.Header["typ"] = "runbox-access+jwt"
	tok.Header["kid"] = signing.id
	return tok.SignedString(signing.key)
}

// Cluster workload monitoring
