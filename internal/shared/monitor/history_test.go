package monitor

import (
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
	"testing"
	"time"
)

func TestScopeAndIntervals(t *testing.T) {
	end := time.Now().UTC()
	q := Query{Groups: []string{"blue"}, Namespaces: []string{"team"}, Start: end.Add(-time.Hour), Step: 5 * time.Minute, End: end}
	event := sandbox.Execution{Group: "blue", Namespace: "team", IdentityHash: "alice", DurationMS: 120, FinishedAt: q.Start}
	var history Journal
	history.Record(event)
	event.Reason = "timeout"
	event.FinishedAt = end.Add(-time.Second)
	history.Record(event)
	event.Group = "red"
	history.Record(event)
	event.Group = "blue"
	event.Namespace = "sales"
	history.Record(event)
	event.Namespace = "team"
	event.FinishedAt = end
	history.Record(event)
	sample := history.Since(0)
	got := q.Summarize(sample)
	if got.Completed != 2 || got.Failed != 1 || got.DurationMS != 240 || got.ExecutingWorkspaces != 1 || len(got.Recent) != 2 || len(got.Failures) != 1 || got.Intervals[0].Completed != 1 || got.Intervals[11].Failed != 1 {
		t.Fatalf("bad aggregation: %+v", got)
	}
	if len(history.Since(sample.Cursor).Events) != 0 {
		t.Fatal("imported an event twice")
	}
	merged := q.Empty()
	got.Machines = []sandbox.Machine{{NodeID: "private"}}
	q.Merge(&merged, "node_a", &got)
	q.Merge(&merged, "node_b", nil)
	if !merged.Partial || len(merged.Machines) != 0 || merged.Recent[0].NodeID != "node_a" {
		t.Fatalf("invalid merged view: %+v", merged)
	}
}
func TestJournalOverrun(t *testing.T) {
	var j Journal
	now := time.Now().UTC()
	for i := range Capacity + 3 {
		j.Record(sandbox.Execution{FinishedAt: now, DurationMS: int64(i)})
	}
	s := j.Since(0)
	if len(s.Events) != Capacity || s.LostAt.IsZero() || s.Events[0].DurationMS != 3 || s.Cursor != Capacity+3 {
		t.Fatal("invalid history bounds")
	}
	if delta := j.Since(Capacity + 2); len(delta.Events) != 1 || !delta.LostAt.IsZero() {
		t.Fatal("lost cursor progress")
	}
}
