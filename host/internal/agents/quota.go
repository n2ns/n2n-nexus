package agents

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/store"
)

// quotaData is what an event of type quota keeps: the sessions it stopped and, when the client names it, the
// end. An account is never named: sessions of one client whose quota comes back at the same time share it.
type quotaData struct {
	Sessions []eventSession `json:"sessions"`
	ResetsAt string         `json:"resetsAt,omitempty"`
	// Reset is ResetsAt in milliseconds.
	Reset int64 `json:"reset,omitempty"`
}

// The times computed for two sessions of one account differ by the time between their errors.
const sameQuota = 2 * time.Minute

// usedUpQuota: the turn ended because the account has no quota left.
func usedUpQuota(input map[string]any) bool {
	kind, _ := input["error"].(string)
	return input["quota_resets_at"] != nil || kind == "rate_limit" || kind == "billing_error"
}

// takeQuota keeps one event for a used up quota, whatever number of sessions it stops (mu held).
func (a *Agents) takeQuota(client, id string, input map[string]any) {
	given, _ := input["quota_resets_at"].(string)
	if given == "" {
		if input["ended_by"] == nil {
			a.quotaOver(id, goneBack)
		}
		return
	}
	now := a.o.Clock.Now()
	resets, err := time.Parse(time.RFC3339, given)
	if err != nil || !resets.After(now) {
		return
	}
	a.logErr("quota event", a.storage.tx(func(tx *sql.Tx) error {
		s, err := getSession(tx, id)
		if err != nil || s == nil {
			return err
		}
		data := quotaData{ResetsAt: callTime(resets.UnixMilli()), Reset: resets.UnixMilli()}
		prefix := "quota:" + client + ":"
		key, raw := prefix+fmt.Sprint(resets.Unix()), ""
		err = tx.QueryRow(`SELECT id,data FROM user_events WHERE type=? AND substr(id,1,length(?))=? AND ABS(json_extract(data,'$.reset')-?)<=?`,
			quotaEvent, prefix, prefix, resets.UnixMilli(), sameQuota.Milliseconds()).Scan(&key, &raw)
		known := err == nil
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err == nil && known {
			err = json.Unmarshal([]byte(raw), &data)
		}
		if err != nil || slices.ContainsFunc(data.Sessions, func(s eventSession) bool { return s.ID == id }) {
			return err
		}
		data.Sessions = append(data.Sessions, eventSession{s.ID, s.Name, s.Title})
		var names []string
		for _, s := range data.Sessions {
			names = append(names, cmp.Or(s.Title, s.Name))
		}
		format := "15:04"
		if resets.Local().YearDay() != now.Local().YearDay() {
			format = "2006-01-02 15:04"
		}
		text := fmt.Sprintf(a.o.Contract.Hook.Texts.StallQuotaResetCall, strings.Join(names, ", "), resets.Local().Format(format))
		if !known {
			return putEvent(tx, eventRow{id: key, session: id, kind: quotaEvent, text: text, data: data, at: now}, false, now)
		}
		// It is the same matter: what the user has seen of it does not come back.
		list, err := json.Marshal(data)
		if err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE user_events SET text=?,data=? WHERE id=?", text, string(list), key)
		return err
	}))
	a.notifyEvents()
}

// quotaOver takes back the event about the quota that stopped the session (mu held).
func (a *Agents) quotaOver(id, reason string) {
	n, err := store.Affected(a.storage.db().ExecContext(bg, `UPDATE user_events SET gone=? WHERE type=? AND gone=''
		AND EXISTS(SELECT 1 FROM json_each(data,'$.sessions') WHERE json_extract(value,'$.id')=?)`, reason, quotaEvent, id))
	a.logErr("quota event", err)
	if n > 0 {
		a.notifyEvents()
	}
}
