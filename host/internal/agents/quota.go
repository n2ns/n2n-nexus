package agents

import (
	"cmp"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/store"
)

// quotaStop is a used up quota whose end the client names. An account is never named: sessions of one
// client whose quota comes back at the same time share it.
type quotaStop struct {
	client   string
	resets   time.Time
	sessions []string
}

const (
	// The times computed for two sessions of one account differ by the time between their errors.
	sameQuota = 2 * time.Minute
	// The other sessions of the account that stop now are named in the same call.
	quotaCollect = 20 * time.Second
)

func (q *quotaStop) key() string { return fmt.Sprintf("quota:%s:%d", q.client, q.resets.Unix()) }

// usedUpQuota: the turn ended because the account has no quota left.
func usedUpQuota(input map[string]any) bool {
	kind, _ := input["error"].(string)
	return input["quota_resets_at"] != nil || kind == "rate_limit" || kind == "billing_error"
}

// takeQuota calls the user once for a used up quota, whatever number of sessions it stops (mu held).
func (a *Agents) takeQuota(client, id string, input map[string]any) {
	given, _ := input["quota_resets_at"].(string)
	if given == "" {
		if input["ended_by"] == nil {
			a.quotaOver(id, "a session of the account works again")
		}
		return
	}
	now := a.o.Clock.Now()
	resets, err := time.Parse(time.RFC3339, given)
	if err != nil || !resets.After(now) {
		return
	}
	a.quotas = slices.DeleteFunc(a.quotas, func(q *quotaStop) bool { return !q.resets.After(now) })
	i := slices.IndexFunc(a.quotas, func(q *quotaStop) bool {
		return q.client == client && q.resets.Sub(resets).Abs() <= sameQuota
	})
	if i < 0 {
		q := &quotaStop{client: client, resets: resets}
		// After a restart of the host the item still tells that the call was made.
		var key string
		err := a.storage.db().QueryRowContext(bg, `SELECT id FROM call_items WHERE id LIKE ?1 || '%'
			AND ABS(CAST(substr(id,length(?1)+1) AS INTEGER)-?2)<=?3`, "quota:"+client+":", resets.Unix(), int64(sameQuota.Seconds())).Scan(&key)
		if err == nil {
			a.storage.logCall(key, "does not ring again: %s stopped for the same quota", id)
			return
		}
		if err != sql.ErrNoRows {
			a.logErr("quota call", err)
			return
		}
		a.quotas = append(a.quotas, q)
		i = len(a.quotas) - 1
	}
	q := a.quotas[i]
	if slices.Contains(q.sessions, id) {
		return
	}
	q.sessions = append(q.sessions, id)
	var names []string
	for _, session := range q.sessions {
		if s, err := getSession(a.storage.db(), session); err == nil && s != nil {
			names = append(names, cmp.Or(s.Title, s.Name))
		}
	}
	format := "15:04"
	if resets.Local().YearDay() != now.Local().YearDay() {
		format = "2006-01-02 15:04"
	}
	text := fmt.Sprintf(a.o.Contract.Hook.Texts.StallQuotaResetCall, strings.Join(names, ", "), resets.Local().Format(format))
	a.logErr("quota call", a.storage.tx(func(tx *sql.Tx) error {
		if len(q.sessions) == 1 {
			a.storage.logCall(q.key(), "rings in %v: %s stopped without quota until %s", quotaCollect, id, store.ISO(resets))
			return enqueueResult(tx, q.key(), id, "", "", "blocked", text, now, now.Add(quotaCollect), "waiting")
		}
		a.storage.logCall(q.key(), "%s stopped for the same quota: no second call", id)
		_, err := tx.Exec("UPDATE call_items SET text=? WHERE id=? AND state NOT IN ('active','seen')", text, q.key())
		return err
	}))
	a.notifyCalls()
}

// quotaOver takes back the call about the quota that stopped the session (mu held).
func (a *Agents) quotaOver(id, why string) {
	for _, q := range a.quotas {
		if !slices.Contains(q.sessions, id) {
			continue
		}
		n, err := store.Affected(a.storage.db().ExecContext(bg, "UPDATE call_items SET state='seen' WHERE id=? AND state!='seen' AND "+takeable, q.key()))
		a.logErr("quota call", err)
		if n > 0 {
			a.storage.logCall(q.key(), "taken back: %s", why)
			a.notifyCalls()
		}
	}
}

// expireQuota takes back the calls that the user has not answered when the quota comes back.
func (a *Agents) expireQuota(tx *sql.Tx, now int64) error {
	_, err := tx.Exec(`UPDATE call_items SET state='seen' WHERE id LIKE 'quota:%' AND (state IN ('waiting','queued') OR `+unanswered+`)
		AND CAST(replace(id, rtrim(id,'0123456789'), '') AS INTEGER)*1000<=?`, now)
	return err
}
