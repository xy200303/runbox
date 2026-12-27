// Package model implements GORM persistence for cluster control-plane and worker membership tables.
package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type clusterRow struct {
	Slot       int    `gorm:"primaryKey;autoIncrement:false"`
	ID         string `gorm:"uniqueIndex"`
	Enabled    bool
	Approval   string
	TokenID    string
	Digest     string
	Sealed     []byte
	SealedSeed []byte
	PublicKey  []byte
	PriorKey   []byte
	PriorUntil time.Time
}

func (clusterRow) TableName() string { return "clusters" }

type nodeRow struct {
	ID         string `gorm:"primaryKey"`
	Endpoint   string `gorm:"uniqueIndex"`
	VolumeID   string `gorm:"uniqueIndex"`
	Status     string `gorm:"index"`
	Digest     string
	Epoch      string
	Version    string
	Features   map[string]bool `gorm:"serializer:json"`
	CreatedAt  time.Time
	LeaseUntil *time.Time
}

func (nodeRow) TableName() string { return "nodes" }

type assignmentRow struct {
	Group        string `gorm:"column:group_name;index;not null;default:''"`
	Delivery     string `json:"delivery"`
	PolicyFailed bool   `json:"-"`
	Subject      string `gorm:"primaryKey;size:64"`
	Namespace    string `gorm:"index"`
	NodeID       string `gorm:"index"`
	Epoch        string
	Receipt      string
	CreatedAt    time.Time
}

func (assignmentRow) TableName() string { return "assignments" }

type localMemberRow struct {
	Slot       int `gorm:"primaryKey;autoIncrement:false"`
	ClusterID  string
	NodeID     string
	NodeToken  string
	Epoch      string
	Controller string
	Endpoint   string
	VolumeID   string
}

func (localMemberRow) TableName() string { return "local_members" }

func toClusterMeta(r clusterRow) service.ClusterMeta {
	return service.ClusterMeta{
		Slot:       r.Slot,
		ID:         r.ID,
		Enabled:    r.Enabled,
		Approval:   r.Approval,
		TokenID:    r.TokenID,
		Digest:     r.Digest,
		Sealed:     r.Sealed,
		SealedSeed: r.SealedSeed,
		PublicKey:  r.PublicKey,
		PriorKey:   r.PriorKey,
		PriorUntil: r.PriorUntil,
	}
}

func fromClusterMeta(m service.ClusterMeta) clusterRow {
	return clusterRow{
		Slot:       1,
		ID:         m.ID,
		Enabled:    m.Enabled,
		Approval:   m.Approval,
		TokenID:    m.TokenID,
		Digest:     m.Digest,
		Sealed:     m.Sealed,
		SealedSeed: m.SealedSeed,
		PublicKey:  m.PublicKey,
		PriorKey:   m.PriorKey,
		PriorUntil: m.PriorUntil,
	}
}

func toNodeMeta(r nodeRow) service.NodeMeta {
	return service.NodeMeta{
		ID:         r.ID,
		Endpoint:   r.Endpoint,
		VolumeID:   r.VolumeID,
		Status:     r.Status,
		Digest:     r.Digest,
		Epoch:      r.Epoch,
		Version:    r.Version,
		Features:   r.Features,
		CreatedAt:  r.CreatedAt,
		LeaseUntil: r.LeaseUntil,
	}
}

func toAssignment(r assignmentRow) service.Assignment {
	return service.Assignment{
		Group:        r.Group,
		Delivery:     r.Delivery,
		PolicyFailed: r.PolicyFailed,
		Subject:      r.Subject,
		Namespace:    r.Namespace,
		NodeID:       r.NodeID,
		Epoch:        r.Epoch,
		Receipt:      r.Receipt,
		CreatedAt:    r.CreatedAt,
	}
}

type Store struct {
	db *gorm.DB
}

var (
	_ service.Store       = (*Store)(nil)
	_ service.WorkerStore = (*Store)(nil)
)

func New(dbStore *database.Store) *Store {
	return &Store{db: dbStore.DB()}
}

func NewWithDB(db *gorm.DB) *Store {
	return &Store{db: db}
}

func HasWorkerMemberTable(dbStore *database.Store) bool {
	return dbStore.DB().Migrator().HasTable(&localMemberRow{})
}

func (s *Store) LoadOrInitCluster(ctx context.Context, initFn func() (service.ClusterMeta, error)) (service.ClusterMeta, error) {
	if err := s.db.WithContext(ctx).AutoMigrate(&clusterRow{}, &nodeRow{}, &assignmentRow{}, &migrationRow{}, &database.AuditRow{}); err != nil {
		return service.ClusterMeta{}, errors.New("cluster schema migration failed")
	}
	var cl clusterRow
	err := s.db.WithContext(ctx).Where("slot = ?", 1).First(&cl).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var n int64
		for _, tbl := range []any{&nodeRow{}, &assignmentRow{}} {
			if s.db.WithContext(ctx).Model(tbl).Count(&n).Error != nil || n != 0 {
				return service.ClusterMeta{}, errors.New("incomplete cluster metadata")
			}
		}
		meta, initErr := initFn()
		if initErr != nil {
			return service.ClusterMeta{}, initErr
		}
		cl = fromClusterMeta(meta)
		if txErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if e := tx.Create(&cl).Error; e != nil {
				return e
			}
			return database.RecordAudit(tx, database.AuditRow{Actor: "local", Action: "cluster.initialize", Target: cl.ID})
		}); txErr != nil {
			return service.ClusterMeta{}, errors.New("cluster initialization failed, verify database and signing key before retrying")
		}
		return toClusterMeta(cl), nil
	}
	if err != nil {
		return service.ClusterMeta{}, sandbox.NewError(503, "cluster_unavailable", "cluster state unavailable")
	}
	return toClusterMeta(cl), nil
}

func (s *Store) GetCluster(ctx context.Context) (service.ClusterMeta, error) {
	var cl clusterRow
	if err := s.db.WithContext(ctx).First(&cl, "slot = ?", 1).Error; err != nil {
		return service.ClusterMeta{}, sandbox.NewError(503, "cluster_unavailable", "cluster state unavailable")
	}
	return toClusterMeta(cl), nil
}

func (s *Store) UpdateJoin(ctx context.Context, actor, requestID, action string, mutate func(*service.ClusterMeta) (any, string, string, error)) (any, error) {
	var result any
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cl clusterRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&cl, "slot = ?", 1).Error; err != nil {
			return err
		}
		meta := toClusterMeta(cl)
		oldTokenID := meta.TokenID
		out, replacement, changes, mErr := mutate(&meta)
		if mErr != nil {
			return mErr
		}
		result = out
		ev := database.AuditRow{
			Actor:       actor,
			RequestID:   requestID,
			Action:      "join." + action,
			Target:      oldTokenID,
			Replacement: replacement,
			Changes:     changes,
		}
		if action != "reveal" {
			updated := fromClusterMeta(meta)
			if err := tx.Save(&updated).Error; err != nil {
				return err
			}
		}
		return database.RecordAudit(tx, ev)
	})
	return result, err
}

func (s *Store) RotateClusterKey(ctx context.Context, clusterID string, expectedPrior []byte, newPub, newSealedSeed []byte, until time.Time, targetID, oldID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cl clusterRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&cl, "slot = ?", 1).Error; err != nil {
			return err
		}
		if cl.ID != clusterID || !bytes.Equal(cl.PublicKey, expectedPrior) {
			return errors.New("cluster signing key changed")
		}
		cl.PriorKey, cl.PriorUntil, cl.PublicKey = expectedPrior, until, newPub
		if len(newSealedSeed) > 0 {
			cl.SealedSeed = newSealedSeed
		}
		if err := tx.Save(&cl).Error; err != nil {
			return err
		}
		return database.RecordAudit(tx, database.AuditRow{Actor: "local", Action: "cluster.signing.rotate", Target: targetID, Replacement: oldID})
	})
}

func (s *Store) RegisterNode(ctx context.Context, joinTokenDigest string, makeNode func(service.ClusterMeta) (service.NodeMeta, error)) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cl clusterRow
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&cl, "slot = ?", 1).Error; err != nil {
			return err
		}
		if joinTokenDigest == "" || subtle.ConstantTimeCompare([]byte(joinTokenDigest), []byte(cl.Digest)) != 1 {
			return sandbox.Unauthorized("invalid join token")
		}
		if !cl.Enabled {
			return sandbox.Forbidden("registration paused")
		}
		nm, err := makeNode(toClusterMeta(cl))
		if err != nil {
			return err
		}
		row := nodeRow{
			ID:       nm.ID,
			Endpoint: nm.Endpoint,
			VolumeID: nm.VolumeID,
			Status:   nm.Status,
			Epoch:    nm.Epoch,
			Digest:   nm.Digest,
			Version:  nm.Version,
			Features: nm.Features,
		}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected != 1 {
			return sandbox.Conflict("already_registered", "worker volume or endpoint already registered")
		}
		return database.RecordAudit(tx, database.AuditRow{Actor: cl.TokenID, Action: "node.join", Target: row.ID})
	})
}

func (s *Store) ChangeNode(ctx context.Context, id, actor, requestID, action string, checkResume func(service.NodeMeta) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n nodeRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&n, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return sandbox.NotFound("node not found")
			}
			return err
		}
		switch action {
		case "approve":
			if n.Status != service.Pending {
				return sandbox.Conflict("node_state", "node is not pending")
			}
			n.Status = service.Checking
		case "drain":
			if n.Status != service.Ready && n.Status != service.Checking && n.Status != service.Draining {
				return sandbox.Conflict("node_state", "cannot drain this node")
			}
			n.Status = service.Draining
		case "resume":
			if n.Status != service.Draining || n.Digest == "" || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
				return sandbox.Conflict("node_state", "expected an active draining worker")
			}
			if checkResume != nil {
				if err := checkResume(toNodeMeta(n)); err != nil {
					return err
				}
			}
			n.Status = service.Ready
		case "remove":
			if n.Status != service.Pending && n.Status != service.Draining {
				return sandbox.Conflict("node_state", "drain node before removal")
			}
			var count int64
			if err := tx.Model(&assignmentRow{}).Where("node_id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 || (n.LeaseUntil != nil && n.LeaseUntil.After(time.Now())) {
				return sandbox.Conflict("active_leases", "node still has workspace assignments or an active lease")
			}
			n.Status = service.Revoked
			n.Digest = ""
			n.Endpoint = "revoked:" + n.ID
		default:
			return sandbox.BadRequest("invalid node action")
		}
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		return database.RecordAudit(tx, database.AuditRow{Actor: actor, RequestID: requestID, Action: "node." + action, Target: id})
	})
}

func (s *Store) PendingReceiptCount(ctx context.Context, nodeID, boot string) (int64, error) {
	var pending int64
	err := s.db.WithContext(ctx).Model(&assignmentRow{}).Where("node_id = ? AND (receipt <> ? OR policy_failed)", nodeID, boot).Count(&pending).Error
	return pending, err
}

func (s *Store) ListActiveNodes(ctx context.Context) ([]service.NodeMeta, []service.AssignmentTotal, error) {
	var rows []nodeRow
	db := s.db.WithContext(ctx)
	if err := db.Where("status <> ?", service.Revoked).Order("created_at").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	var totals []service.AssignmentTotal
	if err := db.Model(&assignmentRow{}).Select("node_id, receipt, COUNT(*) AS total, COUNT(CASE WHEN policy_failed THEN 1 END) AS failed").Group("node_id, receipt").Scan(&totals).Error; err != nil {
		return nil, nil, err
	}
	out := make([]service.NodeMeta, 0, len(rows))
	for _, r := range rows {
		out = append(out, toNodeMeta(r))
	}
	return out, totals, nil
}

func (s *Store) ListMonitorNodes(ctx context.Context) ([]service.NodeMeta, error) {
	var rows []nodeRow
	if err := s.db.WithContext(ctx).Select("id", "epoch", "status", "lease_until").Where("status IN ?", []string{service.Ready, service.Draining, service.Checking}).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]service.NodeMeta, 0, len(rows))
	for _, r := range rows {
		out = append(out, toNodeMeta(r))
	}
	return out, nil
}

func (s *Store) GetNode(ctx context.Context, id string) (service.NodeMeta, error) {
	var r nodeRow
	if err := s.db.WithContext(ctx).First(&r, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return service.NodeMeta{}, sandbox.NotFound("node not found")
		}
		return service.NodeMeta{}, err
	}
	return toNodeMeta(r), nil
}

func (s *Store) UpsertLocalNode(ctx context.Context, volumeID, defaultID, advertiseURL, version string, features map[string]bool, schedulable bool, leaseUntil time.Time) (service.NodeMeta, error) {
	var n nodeRow
	db := s.db.WithContext(ctx)
	err := db.First(&n, "volume_id = ?", volumeID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		status := service.Ready
		if !schedulable {
			status = service.Draining
		}
		n = nodeRow{
			ID:         defaultID,
			Endpoint:   advertiseURL,
			VolumeID:   volumeID,
			Status:     status,
			Epoch:      rand.Text(),
			Digest:     "local:" + defaultID,
			Version:    version,
			Features:   features,
			LeaseUntil: &leaseUntil,
		}
		if err := db.Create(&n).Error; err != nil {
			return service.NodeMeta{}, err
		}
	} else if err != nil {
		return service.NodeMeta{}, err
	} else {
		n.Endpoint = advertiseURL
		n.Version = version
		n.Features = features
		n.LeaseUntil = &leaseUntil
		if !schedulable && n.Status == service.Ready {
			n.Status = service.Draining
		}
		if err := db.Save(&n).Error; err != nil {
			return service.NodeMeta{}, err
		}
	}
	return toNodeMeta(n), nil
}

func (s *Store) AdoptAssignments(ctx context.Context, rows []service.Assignment) []service.Assignment {
	db := s.db.WithContext(ctx)
	var adopted []service.Assignment
	for _, a := range rows {
		r := assignmentRow{
			Group:     a.Group,
			Subject:   a.Subject,
			Namespace: a.Namespace,
			NodeID:    a.NodeID,
			Epoch:     a.Epoch,
			Delivery:  a.Delivery,
			Receipt:   a.Receipt,
		}
		res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
		if res.Error != nil {
			continue
		}
		if res.RowsAffected == 0 {
			owner, err := s.GetNodeAssignment(ctx, a.Subject, a.NodeID)
			if err != nil || owner.Epoch != a.Epoch {
				continue
			}
			if owner.Group == "" && s.BindAssignmentGroup(ctx, a.Subject, a.Group) != nil {
				continue
			}
		}
		adopted = append(adopted, a)
	}
	return adopted
}

func (s *Store) UpdateHeartbeat(ctx context.Context, id, rawDigest, volumeID, endpoint, epoch, boot, version string, features map[string]bool, healthy bool, gatewayEq bool, expires time.Time, acks []service.ReceiptAck) (service.NodeMeta, bool, error) {
	var n nodeRow
	var established bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&n, "id = ?", id).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err != nil || n.Status == service.Revoked || rawDigest == "" || subtle.ConstantTimeCompare([]byte(rawDigest), []byte(n.Digest)) != 1 {
			return sandbox.Unauthorized("invalid node token")
		}
		if volumeID != n.VolumeID || endpoint != n.Endpoint || epoch != n.Epoch {
			return sandbox.Conflict("node_mismatch", "node binding mismatch")
		}
		if n.Status == service.Pending {
			return nil
		}
		established = n.Status == service.Ready || n.Status == service.Draining
		if n.Status != service.Draining {
			n.Status = service.Checking
			if healthy && (established || gatewayEq) {
				n.Status = service.Ready
			}
		}
		n.LeaseUntil = &expires
		n.Features = features
		n.Version = version
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		if len(acks) > 0 {
			type batch struct {
				delivery string
				group    string
				failed   bool
			}
			groups := map[batch][]string{}
			for _, ack := range acks {
				k := batch{ack.Delivery, ack.Group, ack.Failed}
				groups[k] = append(groups[k], ack.Subject)
			}
			for k, subjects := range groups {
				updates := map[string]any{"receipt": boot, "policy_failed": k.failed}
				if k.group != "" {
					updates["group_name"] = gorm.Expr("CASE WHEN group_name = '' THEN ? ELSE group_name END", k.group)
				}
				if err := tx.Model(&assignmentRow{}).Where("node_id = ? AND epoch = ? AND delivery = ? AND subject IN ?", n.ID, n.Epoch, k.delivery, subjects).
					Updates(updates).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	return toNodeMeta(n), established, err
}

func (s *Store) SaveLocalNodeBeat(ctx context.Context, nodeID, version string, features map[string]bool, healthy bool, expires time.Time) (service.NodeMeta, error) {
	var n nodeRow
	db := s.db.WithContext(ctx)
	if err := db.First(&n, "id = ?", nodeID).Error; err != nil {
		return service.NodeMeta{}, err
	}
	if n.Status == service.Checking && healthy {
		n.Status = service.Ready
	}
	n.LeaseUntil = &expires
	n.Features = features
	n.Version = version
	if err := db.Save(&n).Error; err != nil {
		return service.NodeMeta{}, err
	}
	return toNodeMeta(n), nil
}

func (s *Store) PendingAssignments(ctx context.Context, nodeID, epoch, boot string, limit int) ([]service.Assignment, error) {
	var rows []assignmentRow
	if err := s.db.WithContext(ctx).Where("node_id = ? AND epoch = ? AND receipt <> ?", nodeID, epoch, boot).Order("created_at").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]service.Assignment, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAssignment(r))
	}
	return out, nil
}

func (s *Store) AckLocalAssignment(ctx context.Context, subject, nodeID, boot string, failed bool) error {
	return s.db.WithContext(ctx).Model(&assignmentRow{}).Where("subject = ? AND node_id = ?", subject, nodeID).
		Updates(map[string]any{"receipt": boot, "policy_failed": failed}).Error
}

func (s *Store) FindOrCreateAssignment(ctx context.Context, sub, group, ns, chosenNodeID string) (service.Assignment, error) {
	var found assignmentRow
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n nodeRow
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&n, "id = ?", chosenNodeID).Error; err != nil {
			return err
		}
		if n.Status != service.Ready || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
			return sandbox.NewError(503, "cluster_unavailable", "cluster state unavailable")
		}
		a := assignmentRow{Subject: sub, Group: group, Namespace: ns, NodeID: n.ID, Epoch: n.Epoch, Delivery: rand.Text()}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&a).Error; err != nil {
			return err
		}
		return tx.First(&found, "subject = ?", sub).Error
	})
	return toAssignment(found), err
}

// Only fill missing metadata on upgraded assignments. Never change a known group.
func (s *Store) BindAssignmentGroup(ctx context.Context, subject, group string) error {
	return s.db.WithContext(ctx).Model(&assignmentRow{}).Where("subject = ? AND group_name = ''", subject).Update("group_name", group).Error
}

func (s *Store) GetAssignment(ctx context.Context, sub string) (service.Assignment, error) {
	var r assignmentRow
	err := s.db.WithContext(ctx).First(&r, "subject = ?", sub).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return service.Assignment{}, sandbox.NotFound("identity not found")
	}
	return toAssignment(r), err
}

func (s *Store) GetNodeAssignment(ctx context.Context, sub, nodeID string) (service.Assignment, error) {
	var r assignmentRow
	err := s.db.WithContext(ctx).First(&r, "subject = ? AND node_id = ?", sub, nodeID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return service.Assignment{}, sandbox.NotFound("identity not found")
	}
	return toAssignment(r), err
}

func (s *Store) ListNodeAssignments(ctx context.Context, sourceNodeID, identityHash, namespace string) ([]service.Assignment, error) {
	q := s.db.WithContext(ctx).Where("node_id = ?", sourceNodeID)
	if identityHash != "" {
		q = q.Where("subject = ?", identityHash)
	}
	if namespace != "" {
		q = q.Where("namespace = ?", namespace)
	}
	var rows []assignmentRow
	if err := q.Order("created_at").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]service.Assignment, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAssignment(r))
	}
	return out, nil
}

func (s *Store) InvalidateAssignments(ctx context.Context, t admission.Scope) error {
	q := s.db.WithContext(ctx).Model(&assignmentRow{})
	switch {
	case t.Key != "":
		q = q.Where("subject = ? AND namespace = ?", t.Key, t.Namespace)
	case t.Namespace != "":
		q = q.Where("namespace = ?", t.Namespace)
	default:
		q = q.Where("1 = 1")
	}
	return q.Updates(map[string]any{"receipt": "", "delivery": rand.Text(), "policy_failed": false}).Error
}

func (s *Store) scopedAssignments(ctx context.Context, scope service.MonitorScope) *gorm.DB {
	q := s.db.WithContext(ctx).Model(&assignmentRow{})
	if scope.Groups != nil {
		q = q.Where("group_name IN ?", scope.Groups)
	}
	if scope.Namespaces != nil {
		q = q.Where("namespace IN ?", scope.Namespaces)
	}
	return q
}

func (s *Store) NamespaceAssignmentCounts(ctx context.Context, scope service.MonitorScope) ([]service.NamespaceNodeCount, error) {
	var counts []service.NamespaceNodeCount
	err := s.scopedAssignments(ctx, scope).Select("node_id, epoch, group_name, namespace, COUNT(*) AS total").Group("node_id, epoch, group_name, namespace").Scan(&counts).Error
	return counts, err
}

func (s *Store) DistinctAssignedTargets(ctx context.Context, scope service.MonitorScope) ([]service.NodeEpochTarget, error) {
	var targets []service.NodeEpochTarget
	err := s.scopedAssignments(ctx, scope).Distinct("node_id", "epoch").Find(&targets).Error
	return targets, err
}

func (s *Store) AssignmentsForSubjects(ctx context.Context, scope service.MonitorScope, subjects []string) (map[string]service.Assignment, error) {
	out := make(map[string]service.Assignment, len(subjects))
	for batch := range slices.Chunk(subjects, 500) {
		var rows []assignmentRow
		if err := s.scopedAssignments(ctx, scope).Where("subject IN ?", batch).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.Subject] = toAssignment(r)
		}
	}
	return out, nil
}

func (s *Store) AssignmentPage(ctx context.Context, scope service.MonitorScope, after string, limit int) ([]service.Assignment, error) {
	q := s.scopedAssignments(ctx, scope)
	if after != "" {
		q = q.Where("subject > ?", after)
	}
	var rows []assignmentRow
	if err := q.Order("subject").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]service.Assignment, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAssignment(r))
	}
	return out, nil
}

func (s *Store) FindScopedAssignment(ctx context.Context, scope service.MonitorScope, subject, nodeID string) (service.Assignment, error) {
	var r assignmentRow
	err := s.scopedAssignments(ctx, scope).Where("subject = ? AND node_id = ?", subject, nodeID).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return service.Assignment{}, sandbox.NotFound("task not found")
	}
	return toAssignment(r), err
}

func (s *Store) RecordAudit(ctx context.Context, actor, requestID, action, target string, namespaces []string) error {
	return database.RecordAudit(s.db.WithContext(ctx), database.AuditRow{
		Actor:      actor,
		RequestID:  requestID,
		Action:     action,
		Target:     target,
		Namespaces: namespaces,
	})
}

// WorkerStore implementation

func (s *Store) LoadMember(ctx context.Context) (service.LocalMember, bool, error) {
	if err := s.db.WithContext(ctx).AutoMigrate(&localMemberRow{}, &database.AuditRow{}); err != nil {
		return service.LocalMember{}, false, errors.New("cannot initialize worker state")
	}
	var r localMemberRow
	err := s.db.WithContext(ctx).First(&r, "slot = ?", 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return service.LocalMember{}, false, nil
	}
	if err != nil {
		return service.LocalMember{}, false, errors.New("cannot read worker membership")
	}
	return service.LocalMember{
		ClusterID:  r.ClusterID,
		NodeID:     r.NodeID,
		NodeToken:  r.NodeToken,
		Epoch:      r.Epoch,
		Controller: r.Controller,
		Endpoint:   r.Endpoint,
		VolumeID:   r.VolumeID,
	}, true, nil
}

func (s *Store) SaveMember(ctx context.Context, m service.LocalMember) error {
	row := localMemberRow{
		Slot:       1,
		ClusterID:  m.ClusterID,
		NodeID:     m.NodeID,
		NodeToken:  m.NodeToken,
		Epoch:      m.Epoch,
		Controller: m.Controller,
		Endpoint:   m.Endpoint,
		VolumeID:   m.VolumeID,
	}
	if s.db.WithContext(ctx).Save(&row).Error != nil {
		return errors.New("cannot persist membership, verify registration on controller")
	}
	return nil
}
