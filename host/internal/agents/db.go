package agents

import (
	"context"
	"database/sql"
	"time"

	"github.com/n2ns/n2n-nexus/host/internal/protocol"
	"github.com/n2ns/n2n-nexus/host/internal/store"
)

// Queries on the agent tables. Every caller holds Agents.mu, so a read
// followed by a write sees no other agent request in between; statements that
// must commit together run in one transaction. The store has one connection:
// inside a transaction every query goes through the tx.

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// bg: database work is not tied to the request (a client going away must not
// undo a status change it caused).
var bg = context.Background()

type conversationStore struct {
	store *store.Store
	hook  *protocol.Hook
}

func (a *conversationStore) tx(fn func(tx *sql.Tx) error) error { return a.store.Tx(bg, fn) }

func (a *conversationStore) db() *sql.DB { return a.store.DB }

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }
