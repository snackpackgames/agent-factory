package observability

import (
	"fmt"
	"sort"
)

// GitHubRunID returns the attempt-scoped ID of a GitHub Actions run.
func GitHubRunID(repo string, runID int64, attempt int) string {
	return fmt.Sprintf("gh:%s:%d:%d", repo, runID, attempt)
}

// GeminiRunID returns the ID of a Gemini trigger execution.
func GeminiRunID(triggerID, executionID string) string {
	return fmt.Sprintf("gemini-trigger:%s:%s", triggerID, executionID)
}

// SideEffectID returns the ID of an Observed Side Effect.
func SideEffectID(repo string, kind SideEffectKind, subjectID string) string {
	return fmt.Sprintf("gh-effect:%s:%s:%s", repo, kind, subjectID)
}

// Timeline interleaves Runs and Observed Side Effects, newest first.
func Timeline(s RepoSnapshot) []TimelineEntry {
	out := make([]TimelineEntry, 0, len(s.Runs)+len(s.ObservedSideEffects))
	ids := make([]string, 0, cap(out))
	byID := make(map[string]TimelineEntry, cap(out))
	add := func(id string, e TimelineEntry) {
		if _, ok := byID[id]; !ok {
			ids = append(ids, id)
			byID[id] = e
		}
	}
	for _, r := range s.Runs {
		add(r.ID, TimelineEntry{Kind: TimelineRun, At: r.StartedAt, Run: &r})
	}
	for _, e := range s.ObservedSideEffects {
		add(e.ID, TimelineEntry{Kind: TimelineSideEffect, At: e.ObservedAt, SideEffect: &e})
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := byID[ids[i]], byID[ids[j]]
		if !a.At.Equal(b.At) {
			return a.At.After(b.At)
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out
}
