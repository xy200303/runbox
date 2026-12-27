package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	Pending        = "pending"
	Checking       = "checking"
	Ready          = "ready"
	Draining       = "draining"
	Revoked        = "revoked"
	leaseDuration  = 30 * time.Second
	heartbeatTTL   = 15 * time.Second
	accessLifetime = 15 * time.Minute
)

func digest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func revocationDigest(ids []string) string {
	var joined string
	for i, id := range ids {
		if i > 0 {
			joined += "\n"
		}
		joined += id
	}
	return digest(joined)
}

type ClusterMeta struct {
	Slot       int
	ID         string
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

type NodeMeta struct {
	ID         string
	Endpoint   string
	VolumeID   string
	Status     string
	Digest     string
	Epoch      string
	Version    string
	Features   map[string]bool
	CreatedAt  time.Time
	LeaseUntil *time.Time
}

type MonitorScope = contract.MonitorScope

// Migration is the durable handoff decision. A subject can have only one pending move.
type Migration struct {
	Subject                                  string
	ID                                       string
	Source, SourceEpoch, Target, TargetEpoch string
	Phase                                    string
	Deadline                                 time.Time
}

const (
	Copying   = "copying"
	Committed = "committed"
	Aborting  = "aborting"
)

type Assignment struct {
	Group        string
	Delivery     string
	PolicyFailed bool
	Rules        sandbox.PolicyValues
	Subject      string
	Namespace    string
	NodeID       string
	Epoch        string
	Receipt      string
	CreatedAt    time.Time
}

type LocalMember struct {
	ClusterID  string
	NodeID     string
	NodeToken  string
	Epoch      string
	Controller string
	Endpoint   string
	VolumeID   string
}

type AssignmentTotal struct {
	NodeID  string
	Receipt string
	Total   int64
	Failed  int64
}

type NamespaceNodeCount struct {
	GroupName string
	NodeID    string
	Epoch     string
	Namespace string
	Total     int
}

type NodeEpochTarget struct {
	NodeID string
	Epoch  string
}

type ReceiptAck struct {
	Group    string
	Subject  string
	Delivery string
	Failed   bool
}

// Store abstracts cluster Server persistence implemented by cluster/model.
type Store interface {
	LoadOrInitCluster(ctx context.Context, initFn func() (ClusterMeta, error)) (ClusterMeta, error)
	GetCluster(ctx context.Context) (ClusterMeta, error)
	UpdateJoin(ctx context.Context, actor, requestID, action string, mutate func(*ClusterMeta) (any, string, string, error)) (any, error)
	RotateClusterKey(ctx context.Context, clusterID string, expectedPrior []byte, newPub, newSealedSeed []byte, until time.Time, targetID, oldID string) error
	RegisterNode(ctx context.Context, joinTokenDigest string, makeNode func(ClusterMeta) (NodeMeta, error)) error
	ChangeNode(ctx context.Context, id, actor, requestID, action string, checkResume func(NodeMeta) error) error
	PendingReceiptCount(ctx context.Context, nodeID, boot string) (int64, error)
	ListActiveNodes(ctx context.Context) ([]NodeMeta, []AssignmentTotal, error)
	ListMonitorNodes(ctx context.Context) ([]NodeMeta, error)
	GetNode(ctx context.Context, id string) (NodeMeta, error)
	UpsertLocalNode(ctx context.Context, volumeID, defaultID, advertiseURL, version string, features map[string]bool, schedulable bool, leaseUntil time.Time) (NodeMeta, error)
	AdoptAssignments(ctx context.Context, rows []Assignment) []Assignment
	UpdateHeartbeat(ctx context.Context, id, rawDigest, volumeID, endpoint, epoch, boot, version string, features map[string]bool, healthy bool, gatewayEq bool, expires time.Time, acks []ReceiptAck) (NodeMeta, bool, error)
	SaveLocalNodeBeat(ctx context.Context, nodeID, version string, features map[string]bool, healthy bool, expires time.Time) (NodeMeta, error)
	PendingAssignments(ctx context.Context, nodeID, epoch, boot string, limit int) ([]Assignment, error)
	AckLocalAssignment(ctx context.Context, subject, nodeID, boot string, failed bool) error
	FindOrCreateAssignment(ctx context.Context, sub, group, ns, chosenNodeID string) (Assignment, error)
	BindAssignmentGroup(ctx context.Context, subject, group string) error
	GetAssignment(ctx context.Context, sub string) (Assignment, error)
	GetNodeAssignment(ctx context.Context, sub, nodeID string) (Assignment, error)
	ListNodeAssignments(ctx context.Context, sourceNodeID, identityHash, namespace string) ([]Assignment, error)
	StartMigration(context.Context, Migration) error
	DecideMigration(context.Context, Migration, string, string, int64) error
	PendingMigrations(context.Context, time.Time) ([]Migration, error)
	ForgetMigration(context.Context, Migration) error
	InvalidateAssignments(ctx context.Context, scope admission.Scope) error
	NamespaceAssignmentCounts(ctx context.Context, scope MonitorScope) ([]NamespaceNodeCount, error)
	DistinctAssignedTargets(ctx context.Context, scope MonitorScope) ([]NodeEpochTarget, error)
	AssignmentsForSubjects(ctx context.Context, scope MonitorScope, subjects []string) (map[string]Assignment, error)
	AssignmentPage(ctx context.Context, scope MonitorScope, after string, limit int) ([]Assignment, error)
	FindScopedAssignment(ctx context.Context, scope MonitorScope, subject, nodeID string) (Assignment, error)
	RecordAudit(ctx context.Context, actor, requestID, action, target string, namespaces []string) error
}

// WorkerStore abstracts local Worker membership persistence implemented by cluster/model.
type WorkerStore interface {
	LoadMember(ctx context.Context) (LocalMember, bool, error)
	SaveMember(ctx context.Context, m LocalMember) error
}
