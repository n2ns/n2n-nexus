package agents

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// expireConversations runs on hook/tool activity and scheduled cleanup.
// Wake senders before expiring sessions and notifying their subscribers.
func (a *Agents) expireConversations(now time.Time) (int, error) {
	senders, expired, err := a.storage.expireMessages(now)
	if err != nil {
		return 0, err
	}
	a.waiters.wake(senders...)
	stale, err := a.expireStale(now)
	if err != nil {
		return expired, err
	}
	for _, id := range stale {
		subscribers, err := a.storage.fireIdle(id, "offline", now)
		if err != nil {
			return expired, err
		}
		a.waiters.wake(subscribers...)
	}
	return expired, nil
}

// Cleanup (api.Cleaner) expires unread direct messages (telling the senders)
// and broadcast deliveries (telling nobody) past their expiry, deletes
// tool-use bindings past their TTL and, after RetentionDays, read or expired
// direct messages and broadcast deliveries (a broadcast with its last
// delivery), delivered notices, adapter instances not seen and sessions not
// active (with their notices, idle subscriptions, bindings and read cursors)
// that nothing still needs (oldSessions). With dryRun it changes nothing and reports what it would do.
func (a *Agents) Cleanup(ctx context.Context, dryRun bool) (api.Cleanup, error) {
	a.mu.Lock()
	defer a.unlockAndNotifyPeers()
	var out api.Cleanup
	now := a.o.Clock.Now()
	if !dryRun {
		expired, err := a.expireConversations(now)
		out.MessagesExpired = int64(expired)
		if err != nil {
			return out, err
		}
	}
	cutoff := store.ISO(now.AddDate(0, 0, -a.o.RetentionDays))
	bindingCutoff := store.ISO(now.Add(-ms(a.o.Contract.Hook.Timing.ToolUseBindingTtlMs)))
	err := a.o.Store.Tx(ctx, func(tx *sql.Tx) error {
		if dryRun {
			// Simulate expiry inside the rollback, without sending notices or waking anyone.
			// Overdue messages may already be past retention and release their sessions.
			for _, query := range []string{
				"UPDATE agent_messages SET status = 'expired' WHERE status = 'unread' AND expires_at <= ?",
				"UPDATE broadcast_deliveries SET status = 'expired' WHERE status = 'unread' AND broadcast_id IN (SELECT id FROM broadcasts WHERE expires_at <= ?)",
			} {
				n, err := store.Affected(tx.ExecContext(ctx, query, store.ISO(now)))
				if err != nil {
					return err
				}
				out.MessagesExpired += n
			}
		}
		old := "(status = 'read' AND read_at < ?) OR (status = 'expired' AND expires_at < ?)"
		// Replies keep their text when the message they answer goes.
		if _, err := tx.ExecContext(ctx, "UPDATE agent_messages SET reply_to = NULL WHERE reply_to IN (SELECT id FROM agent_messages WHERE "+old+")", cutoff, cutoff); err != nil {
			return err
		}
		var err error
		if out.Messages, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM agent_messages WHERE "+old, cutoff, cutoff)); err != nil {
			return err
		}
		// Broadcast deliveries go by the same rule; a broadcast goes with its
		// last delivery, and replies to it keep their text.
		deliveries, err := store.Affected(tx.ExecContext(ctx, `DELETE FROM broadcast_deliveries WHERE (status = 'read' AND read_at < ?)
			OR (status = 'expired' AND broadcast_id IN (SELECT id FROM broadcasts WHERE expires_at < ?))`, cutoff, cutoff))
		if err != nil {
			return err
		}
		out.Messages += deliveries
		orphan := "SELECT id FROM broadcasts b WHERE b.created_at < ? AND NOT EXISTS (SELECT 1 FROM broadcast_deliveries d WHERE d.broadcast_id = b.id)"
		if _, err := tx.ExecContext(ctx, "UPDATE agent_messages SET reply_to_broadcast = NULL WHERE reply_to_broadcast IN ("+orphan+")", cutoff); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM broadcasts WHERE id IN ("+orphan+")", cutoff); err != nil {
			return err
		}
		if out.Notices, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM agent_notices WHERE notified_at IS NOT NULL AND notified_at < ?", cutoff)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_events WHERE julianday(COALESCE(json_extract(payload,'$.prompt.at'),json_extract(payload,'$.turn.endedAt')))<julianday(?)`,
			store.ISO(now.AddDate(0, 0, -chatHistoryDays))); err != nil {
			return err
		}
		// What is over stays only so that the same report does not bring it back.
		for _, q := range []string{"DELETE FROM user_events WHERE gone != '' AND at < ?", "DELETE FROM said_states WHERE at < ?"} {
			if _, err := tx.ExecContext(ctx, q, now.AddDate(0, 0, -a.o.RetentionDays).UnixMilli()); err != nil {
				return err
			}
		}
		if out.ToolUseBindings, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM tool_use_bindings WHERE created_at <= ?", bindingCutoff)); err != nil {
			return err
		}
		if out.Instances, err = store.Affected(tx.ExecContext(ctx, "DELETE FROM hooked_instances WHERE last_seen_at < ?", cutoff)); err != nil {
			return err
		}
		if out.Sessions, err = a.oldSessions(ctx, tx, cutoff); err != nil {
			return err
		}
		for _, s := range out.Sessions {
			for _, q := range []string{
				"DELETE FROM agent_notices WHERE session_id = ?1",
				"DELETE FROM agent_idle_subscriptions WHERE subscriber_id = ?1 OR target_id = ?1",
				"DELETE FROM tool_use_bindings WHERE session_id = ?1",
				"DELETE FROM read_cursors WHERE instance_id = ?1",
				"DELETE FROM unconfirmed_deliveries WHERE session_id = ?1",
				"DELETE FROM interruptions WHERE session_id = ?1",
				"DELETE FROM session_turns WHERE session_id = ?1",
				"DELETE FROM open_questions WHERE session_id = ?1",
				"DELETE FROM stalls WHERE session_id = ?1",
				"DELETE FROM phone_sessions WHERE session_id = ?1",
				"DELETE FROM agent_sessions WHERE id = ?1",
			} {
				if _, err := tx.ExecContext(ctx, q, s.ID); err != nil {
					return err
				}
			}
		}
		if dryRun {
			return store.ErrDryRun
		}
		return nil
	})
	if err != nil && !errors.Is(err, store.ErrDryRun) {
		return out, err
	}
	if !dryRun {
		for _, s := range out.Sessions {
			a.forgetMonitor(s.ID)
			a.publishTurn(map[string]any{"gone": s.ID})
			delete(a.monitorOwners, s.ID)
			delete(a.prompts, s.ID)
			delete(a.stalls.sessions, s.ID)
			a.delivery.remove(s.ID)
			a.approvals.endBatch(s.ID)
		}
	}
	return out, nil
}

// oldSessions lists the sessions not active since cutoff that no direct
// message, broadcast or broadcast delivery references, that own no unfinished
// dispatched task, take part in no active meeting and hold no wait (mu held).
func (a *Agents) oldSessions(ctx context.Context, tx *sql.Tx, cutoff string) ([]api.CleanedSession, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, s.name FROM session_states s
		WHERE s.last_active_at < ?
			AND NOT EXISTS (SELECT 1 FROM agent_messages m WHERE m.from_id = s.id OR m.to_id = s.id)
			AND NOT EXISTS (SELECT 1 FROM user_events e WHERE e.session_id = s.id AND e.gone = '')
			AND NOT EXISTS (SELECT 1 FROM broadcasts b WHERE b.from_id = s.id)
			AND NOT EXISTS (SELECT 1 FROM broadcast_deliveries d WHERE d.to_id = s.id)
			AND NOT EXISTS (SELECT 1 FROM task_dispatches d JOIN tasks t ON t.id = d.task_id
				WHERE d.owner_id = s.id AND t.status IN ('pending', 'running'))
			AND NOT EXISTS (SELECT 1 FROM meeting_members mm JOIN meetings m ON m.id = mm.meeting_id
				WHERE mm.member_id = s.id AND mm.left_at IS NULL AND m.status = 'active')
		ORDER BY s.last_active_at, s.id`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []api.CleanedSession{}
	for rows.Next() {
		var s api.CleanedSession
		if err := rows.Scan(&s.ID, &s.Name); err != nil {
			return nil, err
		}
		if len(a.waiters[s.ID]) == 0 {
			list = append(list, s)
		}
	}
	return list, rows.Err()
}
