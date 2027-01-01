package core

import (
	"context"
	"testing"
	"time"

	"nexus/host/internal/store"
)

func TestCleanupDeletesOnlyFinishedHandoffsAfterThirtyDays(t *testing.T) {
	h := newHarness(t)
	now := h.clock.Now()
	for _, status := range []string{"open", "taken", "done"} {
		if _, err := h.store.DB.Exec(`INSERT INTO handoffs (id, project, topic, content, status, author_id, author_name, created_at, updated_at)
			VALUES (?, 'web', ?, 'c', ?, 'codex:a', 'a', ?, ?)`, status, status, status, store.ISO(now), store.ISO(now)); err != nil {
			t.Fatal(err)
		}
	}
	h.clock.Set(now.Add(30 * 24 * time.Hour))
	if line, err := h.core.Maintain(context.Background()); err != nil || line != "" {
		t.Fatalf("at the boundary: %q %v", line, err)
	}
	h.clock.Set(now.Add(365 * 24 * time.Hour))
	if line, err := h.core.Maintain(context.Background()); err != nil || line != "cleanup: 1 handoffs" {
		t.Fatalf("got %q %v", line, err)
	}
}
