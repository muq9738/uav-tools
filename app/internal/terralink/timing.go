package terralink

import "time"

// Legacy records have no run-level finish time. UpdatedAt may be an alert or a
// repeated status report, so only caller/node terminal timestamps are evidence.
func inferFinishedAt(run *Run) *time.Time {
	state := deriveState(run)
	if state == "running" || run.CreatedAt.IsZero() {
		return nil
	}
	var finished *time.Time
	include := func(at *time.Time) bool {
		if at == nil || at.IsZero() || at.Before(run.CreatedAt) {
			return false
		}
		if finished == nil || (state == "failed" && at.Before(*finished)) || (state == "succeeded" && at.After(*finished)) {
			value := *at
			finished = &value
		}
		return true
	}
	if state == "succeeded" || run.EndError != "" {
		if !include(run.EndedAt) {
			return nil
		}
	}
	for _, node := range run.Nodes {
		if state == "failed" {
			if node.State == "failed" && !include(node.FinishedAt) {
				return nil
			}
		} else if node.State != "pending" && !include(node.FinishedAt) {
			return nil
		}
	}
	return finished
}
