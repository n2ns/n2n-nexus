package agents

import (
	"cmp"
	"database/sql"
	"fmt"
	"slices"
)

// What makes events outside of call_user, tasks, stalls and quotas: approvals, the windows of Codex and drafts of meetings.

// approvalChanged keeps the event of an approval that was opened or, with a reason, closed (mu held).
func (a *Agents) approvalChanged(p *approval, reason string) {
	switch reason {
	case "":
		a.logErr("approval event", a.keepApprovalEvent(p))
		a.notifyEvents()
	case goneAnswered, goneComputer:
		a.removeEvent(p.ID, goneAnswered)
	default:
		a.removeEvent(p.ID, goneEnded)
	}
	a.windowEvent(p.Session)
}

// A hook asks again under the same ID after a restart of the host, which makes it no new event.
func (a *Agents) keepApprovalEvent(p *approval) error {
	kind := approvalEvent
	if p.Kind == "plan" {
		kind = planEvent
	}
	_, err := a.storage.db().ExecContext(bg, `INSERT INTO user_events(id,session_id,type,text,at,due) VALUES(?1,?2,?3,?4,?5,?5)
		ON CONFLICT(id) DO UPDATE SET gone=''`, p.ID, p.Session, kind,
		fmt.Sprintf(a.o.Contract.Hook.Texts.StallApprovalCall, cmp.Or(p.Title, p.Name)), p.asked.UnixMilli())
	return err
}

// windowEvent keeps the event of a Codex session that waits in its window for what no approval tells (mu held).
func (a *Agents) windowEvent(id string) {
	s := a.stalls.sessions[id]
	if s == nil {
		return
	}
	open := !s.awaiting.IsZero() && !slices.ContainsFunc(a.approvals.asked, func(p *approval) bool { return p.Session == id })
	if open == s.window {
		return
	}
	s.window = open
	key := "window:" + id
	if !open {
		a.removeEvent(key, goneAnswered)
		return
	}
	session, err := getSession(a.storage.db(), id)
	if err == nil && session != nil {
		text := fmt.Sprintf(a.o.Contract.Hook.Texts.StallApprovalCall, cmp.Or(session.Title, session.Name))
		err = putEvent(a.storage.db(), eventRow{id: key, session: id, kind: approvalEvent, text: text, at: s.awaiting}, true, a.o.Clock.Now())
	}
	a.logErr("approval event", err)
	a.notifyEvents()
}

// restoreEvents: what an approval waits for was only in memory. Its hook asks again.
func (a *Agents) restoreEvents() error {
	if _, err := a.storage.db().ExecContext(bg, "UPDATE user_events SET gone=? WHERE type IN (?,?) AND gone=''", goneEnded, approvalEvent, planEvent); err != nil {
		return err
	}
	for _, p := range a.approvals.asked {
		if err := a.keepApprovalEvent(p); err != nil {
			return err
		}
	}
	// The phone of an answered call needs the time to connect again.
	_, err := a.storage.db().ExecContext(bg, "UPDATE call_line SET expires=? WHERE state='answered'", a.o.Clock.Now().Add(resumeTime).UnixMilli())
	return err
}

// takeDrafts follows the formal drafts of the meetings in which a session holds the user's seat.
func takeDrafts(tx *sql.Tx) error {
	const current = `FROM meetings m JOIN meeting_messages p ON p.id=m.current_proposal_id JOIN agent_sessions s ON s.id=m.seat_member_id WHERE m.status='active'`
	if _, err := tx.Exec(`INSERT INTO user_events(id,session_id,type,text,data,at)
		SELECT 'draft:'||m.id||':'||p.seq,s.id,'` + draftEvent + `',p.text,json_object('meetingId',m.id,'draftId',p.seq,'topic',m.topic,'seat',s.id),
			CAST(ROUND(unixepoch(p.timestamp,'subsec')*1000) AS INTEGER) ` + current + `
		ON CONFLICT(id) DO UPDATE SET session_id=excluded.session_id,data=excluded.data WHERE user_events.data!=excluded.data`); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE user_events SET gone=CASE WHEN EXISTS(SELECT 1 FROM meeting_agenda g WHERE g.meeting_id=json_extract(data,'$.meetingId')
		AND g.draft_id=json_extract(data,'$.draftId') AND g.outcome IS NOT NULL) THEN '` + goneAnswered + `' ELSE '` + goneEnded + `' END
		WHERE type='` + draftEvent + `' AND gone='' AND id NOT IN (SELECT 'draft:'||m.id||':'||p.seq ` + current + `)`)
	return err
}
