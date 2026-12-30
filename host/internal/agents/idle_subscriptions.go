package agents

import (
	"database/sql"
	"fmt"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// subscribeIdle adds a one-shot notifyWhenIdle subscription; repeating it restarts its lifetime.
func (a *conversationStore) subscribeIdle(subscriberID, targetID string, now time.Time) error {
	_, err := a.db().ExecContext(bg, "INSERT OR REPLACE INTO agent_idle_subscriptions (subscriber_id, target_id, created_at) VALUES (?, ?, ?)", subscriberID, targetID, store.ISO(now))
	return err
}

// fireIdle: the target finished its turn ("idle") or went offline; every live
// subscriber gets a notice and all subscriptions on the target are dropped.
// Returns the notified subscribers.
func (a *conversationStore) fireIdle(targetID, event string, now time.Time) ([]string, error) {
	return a.fireIdleThrough(targetID, event, now, now)
}

// Recovery only settles subscriptions made before the host restarted.
func (a *conversationStore) fireIdleThrough(targetID, event string, now, through time.Time) ([]string, error) {
	var subscribers []string
	err := a.tx(func(tx *sql.Tx) error {
		target, err := getSession(tx, targetID)
		if err != nil || target == nil {
			return err
		}
		since := now.Add(-ms(a.hook.Timing.IdleSubscriptionTtlMs))
		rows, err := tx.QueryContext(bg, "SELECT subscriber_id FROM agent_idle_subscriptions WHERE target_id = ? AND created_at > ? AND created_at <= ?", targetID, store.ISO(since), store.ISO(through))
		if subscribers, err = store.Append(subscribers, rows, err, store.ScanString); err != nil {
			return err
		}
		text := fmt.Sprintf("%s (%s) finished its turn.", target.Name, target.ID)
		if event == "offline" {
			text = fmt.Sprintf("%s (%s) went offline.", target.Name, target.ID)
		}
		data := api.NoticeData{Type: api.NoticeSessionDone, Session: target.ID, Name: target.Name, Offline: event == "offline"}
		for _, s := range subscribers {
			if err := a.addNotice(tx, s, text, data, now); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(bg, "DELETE FROM agent_idle_subscriptions WHERE target_id = ? AND created_at <= ?", targetID, store.ISO(through))
		return err
	})
	return subscribers, err
}
