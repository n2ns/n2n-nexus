package core

import (
	"database/sql"
	"encoding/json"
	"strings"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

type decisionArgs struct {
	stanceArgs
	ExpectedSeat string `json:"expectedSeat"`
	RequestID    string `json:"requestId"`
}

// decideDraft binds a user's confirmation to the displayed meeting, seat and draft.
// A successful request leaves a receipt on the resolved agenda item. Replaying it
// after a lost response must neither move the seat again nor notify the author twice.
func (c *Core) decideDraft(call api.Call, a decisionArgs) (any, error) {
	who, err := c.identity(call, "decide_draft")
	if err != nil {
		return nil, err
	}
	if who.Kind != api.IdentitySession {
		return nil, api.Errorf("Only a joined session can decide a draft.")
	}
	note := strings.TrimSpace(a.Note)
	if a.Stance == "object" && note == "" {
		return nil, api.Errorf("An objection needs a note: the user's words.")
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"meetingId": a.MeetingID, "messageId": a.MessageID, "stance": a.Stance, "seat": who.ID, "ok": true}
	out := stanceOutcome{confirmed: true}
	err = c.tx(call, func(tx *sql.Tx) error {
		var body string
		var seq int64
		err := tx.QueryRow(`SELECT request_body,result_id FROM meeting_agenda WHERE meeting_id=? AND decided_by=? AND request_id=?`, a.MeetingID, who.ID, a.RequestID).Scan(&body, &seq)
		if err == nil {
			if body != string(raw) {
				return api.Errorf("This requestId was used for a different decision.")
			}
			result["resultId"] = seq
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		m, err := loadMeeting(tx, a.MeetingID)
		if err != nil {
			return err
		}
		joined, err := store.Exists(tx.QueryRow(`SELECT 1 FROM meeting_members WHERE meeting_id=? AND member_id=? AND identity_kind='session' AND left_at IS NULL`, a.MeetingID, who.ID))
		if err != nil {
			return err
		}
		if !joined {
			return api.Errorf("Join the meeting before deciding a draft.")
		}
		seat, err := seatOf(tx, a.MeetingID)
		if err != nil {
			return err
		}
		d, ok, err := currentDraft(tx, a.MeetingID)
		if err != nil {
			return err
		}
		if m.status != "active" || seat != a.ExpectedSeat || !ok || d.seq != a.MessageID {
			result["ok"], result["seat"], result["currentProposalId"] = false, seat, nil
			if m.status == "active" && ok {
				result["currentProposalId"] = d.seq
			}
			return nil
		}
		if _, err := c.moveSeat(tx, a.MeetingID, who); err != nil {
			return err
		}
		if err := c.takeStance(tx, a.stanceArgs, who, note, nil, &out); err != nil {
			return err
		}
		n, err := exec(tx, `UPDATE meeting_agenda SET request_id=?,request_body=?
    WHERE meeting_id=? AND draft_id=? AND decided_by=? AND result_id=?`, a.RequestID, string(raw), a.MeetingID, d.seq, who.ID, out.decisionID)
		if err != nil {
			return err
		}
		if n != 1 {
			return api.Errorf("Cannot confirm the decision on this draft.")
		}
		result["resultId"] = out.decisionID
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out.posted {
		c.notifyStance(a.stanceArgs, who, note, &out)
		c.d.Meetings.MeetingUpdated(a.MeetingID)
	}
	return result, nil
}
