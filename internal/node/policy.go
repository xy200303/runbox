package node

import (
	"context"
	"crypto/rand"
	"errors"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

// Acknowledgements are paired with the actual policy delivery. A delayed
// heartbeat must never clear a subsequent management change.
type Acknowledgement struct {
	Subject  string `json:"subject"`
	Delivery string `json:"delivery"`
	Failed   bool   `json:"failed,omitempty"`
}

func recordReceipts(tx *gorm.DB, n Node, h Heartbeat) error {
	type batch struct {
		delivery string
		failed   bool
	}
	groups := map[batch][]string{}
	for _, ack := range h.Received {
		key := batch{ack.Delivery, ack.Failed}
		groups[key] = append(groups[key], ack.Subject)
	}
	for k, subjects := range groups {
		if err := tx.Model(&Assignment{}).Where("node_id = ? AND epoch = ? AND delivery = ? AND subject IN ?", n.ID, n.Epoch, k.delivery, subjects).
			Updates(map[string]any{"receipt": h.Boot, "policy_failed": k.failed}).Error; err != nil {
			return err
		}
	}
	return nil
}

// Mark only affected leases for refresh in the same transaction as policy
// persistence. An offline Worker catches up through the normal lease path.
func (c *Controller) Invalidate(tx *gorm.DB, t resource.Scope) error {
	db := tx.Model(&Assignment{})
	switch {
	case t.Key != "":
		db = db.Where("subject = ? AND namespace = ?", t.Key, t.Namespace)
	case t.Namespace != "":
		db = db.Where("namespace = ?", t.Namespace)
	default:
		db = db.Where("1 = 1")
	}
	return db.Updates(map[string]any{"receipt": "", "delivery": rand.Text(), "policy_failed": false}).Error
}

func (c *Controller) Owner(ctx context.Context, key string) (Assignment, error) {
	var a Assignment
	err := c.db.WithContext(ctx).First(&a, "subject = ?", key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Assignment{}, sandbox.NotFound("identity not found")
	}
	return a, err
}

func (c *Controller) ResourceCapabilities(ctx context.Context, t resource.Scope) (resource.Capabilities, error) {
	db := c.db.WithContext(ctx)
	nodes := db.Model(&Node{}).Where("status IN ?", []string{Ready, Draining})
	if t.Key != "" {
		nodes = nodes.Where("id IN (?)", db.Model(&Assignment{}).Select("node_id").Where("subject = ? AND namespace = ?", t.Key, t.Namespace))
	} else if t.Namespace != "" {
		// Exclude unrelated nodes when validating an already placed namespace.
		var ids []string
		if err := db.Model(&Assignment{}).Distinct("node_id").Where("namespace = ?", t.Namespace).Pluck("node_id", &ids).Error; err != nil {
			return resource.Capabilities{}, err
		}
		if len(ids) > 0 {
			nodes = nodes.Where("id IN ?", ids)
		}
	}
	var rows []Node
	if err := nodes.Select("id", "features").Find(&rows).Error; err != nil {
		return resource.Capabilities{}, err
	}
	available := resource.Capabilities{Kernel: len(rows) > 0, Network: len(rows) > 0}
	for _, n := range rows {
		available.Kernel = available.Kernel && n.Features["identity_cgroup_v2"]
		available.Network = available.Network && n.Features["identity_network"]
	}
	return available, nil
}

func (c *Controller) GroupUsage(ctx context.Context, owner Assignment) *sandbox.ContainerUsage {
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	report, err := c.request(ctx, owner.NodeID, owner.Epoch, Probe{Kind: "usage", Subjects: []string{owner.Subject}})
	if err != nil {
		return nil
	}
	return report.Usage[owner.Subject].Consumption
}
