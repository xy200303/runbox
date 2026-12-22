package node

import (
	"path/filepath"
	"testing"

	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/store"
)

func TestPolicyReceiptBoundToDeliveryAndOwner(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx := db.DB()
	if err := tx.AutoMigrate(&Assignment{}); err != nil {
		t.Fatal(err)
	}
	n := Node{ID: "alpha", Epoch: "first"}
	for _, ns := range []string{"acme", "other"} {
		a := Assignment{Subject: ns + "-key", Namespace: ns, NodeID: n.ID, Epoch: n.Epoch, Receipt: "previous", Delivery: "before", PolicyFailed: true}
		if err := tx.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}
	get := func(ns string) Assignment {
		t.Helper()
		var a Assignment
		if err := tx.First(&a, "subject = ?", ns+"-key").Error; err != nil {
			t.Fatal(err)
		}
		return a
	}
	c := Controller{}
	if err := c.Invalidate(tx, resource.Scope{Namespace: "acme"}); err != nil {
		t.Fatal(err)
	}
	next := get("acme")
	if next.Receipt != "" || next.PolicyFailed || next.Delivery == "" || next.Delivery == "before" || get("other").Receipt != "previous" {
		t.Fatal("incorrect policy invalidation")
	}
	ack := func(sender Node, delivery string, failed bool) {
		t.Helper()
		if err := recordReceipts(tx, sender, Heartbeat{Boot: "current", Received: []Acknowledgement{{Subject: next.Subject, Delivery: delivery, Failed: failed}}}); err != nil {
			t.Fatal(err)
		}
	}
	ack(n, "before", false)
	ack(Node{ID: "beta", Epoch: n.Epoch}, next.Delivery, false)
	ack(Node{ID: n.ID, Epoch: "old"}, next.Delivery, false)
	if get("acme").Receipt != "" {
		t.Fatal("stale or foreign receipt acknowledged update")
	}
	ack(n, next.Delivery, true)
	if got := get("acme"); got.Receipt != "current" || !got.PolicyFailed {
		t.Fatal("failed delivery went unreported")
	}
	if err := c.Invalidate(tx, resource.Scope{Namespace: "acme", Key: next.Subject}); err != nil {
		t.Fatal(err)
	}
	ack(n, get("acme").Delivery, false)
	if got := get("acme"); got.Receipt != "current" || got.PolicyFailed {
		t.Fatal("fresh receipt missing")
	}
}
