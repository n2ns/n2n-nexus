package core

import (
	"database/sql"
	"strings"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

type agendaItem struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	DraftID   int64  `json:"draftId,omitempty"`
	ResultID  int64  `json:"resultId,omitempty"`
	DecidedBy string `json:"decidedBy,omitempty"`
}

// A draft without an explicit item opens one. Only an explicit reference
// can revise an item: replacing the current draft need not mean revising it.
func recordAgenda(tx *sql.Tx, a sendMessageArgs, seq int64) error {
	if a.AgendaID != 0 {
		n, err := exec(tx, `UPDATE meeting_agenda SET draft_id=? WHERE meeting_id=? AND id=? AND outcome IS NULL`, seq, a.MeetingID, a.AgendaID)
		if err == nil && n == 0 {
			return api.Errorf("No unresolved agenda item #%d in this meeting.", a.AgendaID)
		}
		return err
	}
	if !a.Draft && a.AgendaTitle == "" {
		return nil
	}
	var draft any
	if a.Draft {
		draft = seq
	}
	title := a.AgendaTitle
	if title == "" {
		first, _, _ := strings.Cut(strings.TrimSpace(a.Message), "\n")
		r := []rune(strings.TrimSpace(first))
		title = string(r[:min(len(r), 200)])
	}
	_, err := tx.Exec("INSERT INTO meeting_agenda(meeting_id,id,title,draft_id) VALUES (?,?,?,?)", a.MeetingID, seq, title, draft)
	return err
}

func loadAgenda(tx *sql.Tx, id string, current int64) ([]agendaItem, error) {
	rows, err := tx.Query(`SELECT id,title,COALESCE(outcome,CASE WHEN draft_id IS NULL THEN 'open'
  WHEN draft_id=? THEN 'current' ELSE 'deferred' END),COALESCE(draft_id,0),COALESCE(result_id,0),COALESCE(decided_by,'')
  FROM meeting_agenda WHERE meeting_id=? ORDER BY id`, current, id)
	return store.Append([]agendaItem{}, rows, err, func(rows *sql.Rows) (agendaItem, error) {
		var item agendaItem
		return item, rows.Scan(&item.ID, &item.Title, &item.Status, &item.DraftID, &item.ResultID, &item.DecidedBy)
	})
}

func resolveAgenda(tx *sql.Tx, id string, draft, result int64, by, stance string) error {
	status := "approved"
	if stance == "object" {
		status = "rejected"
	}
	n, err := exec(tx, `UPDATE meeting_agenda SET outcome=?,result_id=?,decided_by=?
  WHERE meeting_id=? AND draft_id=? AND outcome IS NULL`, status, result, by, id, draft)
	if err == nil && n != 1 {
		return api.Errorf("Missing agenda item for draft #%d.", draft)
	}
	return err
}
