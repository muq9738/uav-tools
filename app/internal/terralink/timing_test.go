package terralink

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func applyTimingEvent(t *testing.T, store *Store, event Event) Run {
	t.Helper()
	run, err := store.Apply(event)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestRunTimingWaitsForOverallTerminalState(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	run := applyTimingEvent(t, store, Event{Run: "r", TaskID: "1", Node: "reconstruct", State: "running"})
	created := run.CreatedAt
	if created.Before(before) || run.FinishedAt != nil {
		t.Fatalf("new run: %+v", run)
	}
	run = applyTimingEvent(t, store, Event{Run: "r", End: true})
	if run.State != "running" || run.EndedAt == nil || run.FinishedAt != nil {
		t.Fatalf("caller end stopped reconstruction timing: %+v", run)
	}
	store.Alert(context.Background(), "r", "", "1", "warning while running")
	if got := store.Runs()[0]; got.State != "running" || got.FinishedAt != nil {
		t.Fatalf("alert stopped timing: %+v", got)
	}
	run = applyTimingEvent(t, store, Event{Run: "r", Node: "reconstruct", State: "succeeded"})
	if run.State != "succeeded" || run.FinishedAt == nil || run.FinishedAt.Before(*run.EndedAt) || !run.CreatedAt.Equal(created) {
		t.Fatalf("overall finish: %+v", run)
	}
	finished := *run.FinishedAt
	for _, event := range []Event{{Run: "r", Node: "reconstruct", State: "succeeded"}, {Run: "r", End: true}} {
		run = applyTimingEvent(t, store, event)
		if run.FinishedAt == nil || !run.FinishedAt.Equal(finished) {
			t.Fatalf("duplicate terminal event moved finish: %+v", run)
		}
	}
	store.Alert(context.Background(), "r", "", "1", "late warning")
	restored, err := Open(store.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []Run{store.Runs()[0], restored.Runs()[0]} {
		if !snapshot.CreatedAt.Equal(created) || snapshot.FinishedAt == nil || !snapshot.FinishedAt.Equal(finished) {
			t.Fatalf("finish changed after alert/restart: %+v", snapshot)
		}
	}
}

func TestRunTimingFailureAndRecovery(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Windows 时钟粒度较粗，连续调用可能落在同一刻度；用逐次前进的时钟验证顺序语义。
	clock := time.Now()
	store.now = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}
	run := applyTimingEvent(t, store, Event{Run: "r", TaskID: "1", Node: "reconstruct", State: "running"})
	created := run.CreatedAt
	run = applyTimingEvent(t, store, Event{Run: "r", Node: "writeback", State: "failed"})
	if run.State != "failed" || run.FinishedAt == nil {
		t.Fatalf("a failed node is terminal even with reconstruction running: %+v", run)
	}
	failedAt := *run.FinishedAt
	for _, event := range []Event{{Run: "r", Node: "writeback", State: "failed"}, {Run: "r", Node: "reconstruct", State: "running"}, {Run: "r", End: true}} {
		run = applyTimingEvent(t, store, event)
		if !run.FinishedAt.Equal(failedAt) {
			t.Fatalf("unchanged failure moved finish: %+v", run)
		}
	}
	run = applyTimingEvent(t, store, Event{Run: "r", Node: "writeback", State: "running"})
	if run.State != "running" || run.FinishedAt != nil || !run.CreatedAt.Equal(created) {
		t.Fatalf("recovery should resume timing from original creation: %+v", run)
	}
	applyTimingEvent(t, store, Event{Run: "r", Node: "writeback", State: "succeeded"})
	run = applyTimingEvent(t, store, Event{Run: "r", Node: "reconstruct", State: "succeeded"})
	if run.State != "succeeded" || run.FinishedAt == nil || !run.FinishedAt.After(failedAt) || !run.CreatedAt.Equal(created) {
		t.Fatalf("recovered finish: %+v", run)
	}

	// An exceptional caller end remains a failure until the caller clears it.
	run = applyTimingEvent(t, store, Event{Run: "r", End: true, Message: "lost claim"})
	if run.State != "failed" || run.FinishedAt == nil {
		t.Fatalf("abnormal end: %+v", run)
	}
	failedAt = *run.FinishedAt
	run = applyTimingEvent(t, store, Event{Run: "r", Node: "writeback", State: "succeeded"})
	if run.State != "failed" || !run.FinishedAt.Equal(failedAt) {
		t.Fatalf("node success must not clear EndError: %+v", run)
	}
	run = applyTimingEvent(t, store, Event{Run: "r", End: true})
	if run.State != "succeeded" || run.FinishedAt == nil || !run.FinishedAt.After(failedAt) {
		t.Fatalf("direct terminal recovery should record its completion: %+v", run)
	}
}

func TestLegacyRunTimingEvidence(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	at := func(seconds int) *time.Time {
		value := created.Add(time.Duration(seconds) * time.Second)
		return &value
	}
	cases := []struct {
		name string
		run  Run
		want *time.Time
	}{
		{"success after caller end", Run{EndedAt: at(10), Nodes: map[string]*NodeState{"reconstruct": {State: "succeeded", FinishedAt: at(60)}}}, at(60)},
		{"caller finishes last", Run{EndedAt: at(70), Nodes: map[string]*NodeState{"reconstruct": {State: "succeeded", FinishedAt: at(60)}}}, at(70)},
		{"caller only", Run{EndedAt: at(10)}, at(10)},
		{"failure while running", Run{Nodes: map[string]*NodeState{"reconstruct": {State: "running"}, "writeback": {State: "failed", FinishedAt: at(20)}}}, at(20)},
		{"first failure", Run{Nodes: map[string]*NodeState{"a": {State: "failed", FinishedAt: at(20)}, "b": {State: "failed", FinishedAt: at(30)}}}, at(20)},
		{"abnormal end before failed node", Run{EndedAt: at(10), EndError: "error", Nodes: map[string]*NodeState{"a": {State: "failed", FinishedAt: at(20)}}}, at(10)},
		{"abnormal end", Run{EndedAt: at(10), EndError: "error"}, at(10)},
		{"still reconstructing", Run{EndedAt: at(10), Nodes: map[string]*NodeState{"reconstruct": {State: "running"}}}, nil},
		{"no caller end", Run{Nodes: map[string]*NodeState{"reconstruct": {State: "succeeded", FinishedAt: at(60)}}}, nil},
		{"missing node finish", Run{EndedAt: at(10), Nodes: map[string]*NodeState{"reconstruct": {State: "succeeded"}}}, nil},
		{"missing failed node finish", Run{EndedAt: at(10), Nodes: map[string]*NodeState{"a": {State: "failed"}}}, nil},
		{"one failure lacks evidence", Run{Nodes: map[string]*NodeState{"a": {State: "failed", FinishedAt: at(20)}, "b": {State: "failed"}}}, nil},
		{"missing abnormal end time", Run{EndError: "error"}, nil},
		{"finish predates creation", Run{EndedAt: at(-1)}, nil},
		{"zero finish", Run{EndedAt: &time.Time{}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run.ID, tc.run.TaskID = "legacy", "1"
			tc.run.CreatedAt, tc.run.UpdatedAt = created, *at(3600)
			tc.run.State = deriveState(&tc.run)
			dir := t.TempDir()
			if err := writeJSON(filepath.Join(dir, "runs.json"), []Run{tc.run}); err != nil {
				t.Fatal(err)
			}
			store, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			found, _ := store.Find("legacy")
			for _, run := range []Run{found, store.Runs()[0]} {
				if (run.FinishedAt == nil) != (tc.want == nil) || (tc.want != nil && !run.FinishedAt.Equal(*tc.want)) {
					t.Fatalf("got %v, want %v", run.FinishedAt, tc.want)
				}
			}
			store.Alert(context.Background(), "legacy", "", "1", "late alert")
			run := store.Runs()[0]
			if (run.FinishedAt == nil) != (tc.want == nil) || (tc.want != nil && !run.FinishedAt.Equal(*tc.want)) {
				t.Fatalf("alert fabricated or moved legacy finish: %v", run.FinishedAt)
			}
		})
	}
}

func TestLegacyUnknownTimingStaysUnknownUntilRecovery(t *testing.T) {
	dir := t.TempDir()
	legacy := Run{ID: "legacy", TaskID: "1", State: "failed", Nodes: map[string]*NodeState{"reconstruct": {State: "failed"}}}
	if err := writeJSON(filepath.Join(dir, "runs.json"), []Run{legacy}); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	run := applyTimingEvent(t, store, Event{Run: "legacy", Node: "reconstruct", State: "failed"})
	if run.FinishedAt != nil || !run.CreatedAt.IsZero() {
		t.Fatalf("duplicate failure fabricated historical timing: %+v", run)
	}
	applyTimingEvent(t, store, Event{Run: "legacy", Node: "reconstruct", State: "running"})
	run = applyTimingEvent(t, store, Event{Run: "legacy", Node: "reconstruct", State: "failed"})
	if run.FinishedAt == nil || !run.CreatedAt.IsZero() {
		t.Fatalf("new terminal transition should be recorded without fabricating creation: %+v", run)
	}
}

func TestLegacyUnknownFinishSurvivesDuplicateAndRestart(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		run   Run
		event Event
	}{
		{"node failure", Run{Nodes: map[string]*NodeState{"reconstruct": {State: "failed"}}}, Event{Run: "legacy", Node: "reconstruct", State: "failed"}},
		{"caller error", Run{EndError: "error"}, Event{Run: "legacy", End: true, Message: "error"}},
		{"node success", Run{EndedAt: &created, Nodes: map[string]*NodeState{"reconstruct": {State: "succeeded"}}}, Event{Run: "legacy", Node: "reconstruct", State: "succeeded"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run.ID, tc.run.TaskID = "legacy", "1"
			tc.run.CreatedAt = created
			tc.run.State = deriveState(&tc.run)
			dir := t.TempDir()
			if err := writeJSON(filepath.Join(dir, "runs.json"), []Run{tc.run}); err != nil {
				t.Fatal(err)
			}
			store, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			run := applyTimingEvent(t, store, tc.event)
			if run.FinishedAt != nil {
				t.Fatalf("duplicate filled unknown finish: %+v", run)
			}
			restored, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := restored.Runs()[0]; got.FinishedAt != nil || !got.TimingRecorded {
				t.Fatalf("restart inferred a finish from duplicate event: %+v", got)
			}
		})
	}
}
