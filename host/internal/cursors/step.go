package cursors

import (
	"database/sql"
	"math"

	"nexus/host/internal/store"
)

// Step is where one delivery moved what a reader has read and was told in a
// context, kept to take it back when the delivery fails.
type Step struct {
	Type, ID string
	// From and To are the read cursor before and after; From is NULL when there was none.
	From sql.NullInt64
	To   int64
	// Notified is the notified_id before, NULL for one that is not a member of the meeting.
	Notified sql.NullInt64
	// Read are the parts beyond From of a meeting that were read already (meeting_read_ranges).
	Read []Span
}

// Span is the messages after After up to Last.
type Span struct{ After, Last int64 }

func spans(tx *sql.Tx, reader, meetingID string, from, to int64) ([]Span, error) {
	rows, err := tx.Query("SELECT after_id, last_read_id FROM meeting_read_ranges WHERE instance_id = ? AND context_id = ? AND after_id < ? AND last_read_id > ?", reader, meetingID, to, from)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (Span, error) {
		var r Span
		return r, rows.Scan(&r.After, &r.Last)
	})
}

// Begin is the step of a delivery before it moves anything.
func Begin(tx *sql.Tx, reader, contextType, contextID string) (Step, error) {
	s := Step{Type: contextType, ID: contextID}
	err := tx.QueryRow(`SELECT
		(SELECT last_read_id FROM current_read_cursors WHERE instance_id = ?1 AND context_type = ?2 AND context_id = ?3),
		(SELECT notified_id FROM meeting_members WHERE ?2 = 'meeting' AND member_id = ?1 AND meeting_id = ?3)`,
		reader, contextType, contextID).Scan(&s.From, &s.Notified)
	if err == nil && contextType == "meeting" {
		s.Read, err = spans(tx, reader, contextID, s.From.Int64, math.MaxInt64)
	}
	return s, err
}

// End notes how far the delivery moved the read cursor.
func (s *Step) End(tx *sql.Tx, reader string) error {
	return tx.QueryRow(`SELECT COALESCE((SELECT last_read_id FROM current_read_cursors WHERE instance_id = ? AND context_type = ? AND context_id = ?), 0)`,
		reader, s.Type, s.ID).Scan(&s.To)
}

// Moved: the delivery made something read.
func (s Step) Moved() bool { return s.To > s.From.Int64 }

// Undo makes what the delivery told and made read new and unread again. What
// was read before or since stays read in a meeting (meeting_read_ranges); the global
// chat has the cursor alone, so there it comes again too.
func (s Step) Undo(tx *sql.Tx, reader string) error {
	if s.Notified.Valid {
		if _, err := tx.Exec("UPDATE meeting_members SET notified_id = MIN(notified_id, ?) WHERE meeting_id = ? AND member_id = ?", s.Notified.Int64, s.ID, reader); err != nil {
			return err
		}
	}
	if !s.Moved() {
		return nil
	}
	from := s.From.Int64
	if s.Type == "meeting" {
		n, err := store.Affected(tx.Exec("UPDATE interrupted_reads SET last_read_id = ? WHERE instance_id = ? AND context_id = ? AND last_read_id <= ?", from, reader, s.ID, s.To))
		if err != nil || n != 0 {
			return err
		}
	}
	var read []Span
	var cursor int64
	err := tx.QueryRow("SELECT last_read_id FROM read_cursors WHERE instance_id = ? AND context_type = ? AND context_id = ?", reader, s.Type, s.ID).Scan(&cursor)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if s.Type == "meeting" {
		if read, err = spans(tx, reader, s.ID, from, s.To); err != nil {
			return err
		}
	}
	if cursor > from {
		if _, err := tx.Exec("UPDATE read_cursors SET last_read_id = ? WHERE instance_id = ? AND context_type = ? AND context_id = ?", from, reader, s.Type, s.ID); err != nil {
			return err
		}
		read = append(read, Span{from, cursor})
	}
	if s.Type != "meeting" {
		return nil
	}
	for _, r := range read {
		if _, err := tx.Exec("DELETE FROM meeting_read_ranges WHERE instance_id = ? AND context_id = ? AND after_id = ?", reader, s.ID, r.After); err != nil {
			return err
		}
	}
	for _, r := range read {
		kept := []Span{{r.After, min(r.Last, from)}, {max(r.After, s.To), r.Last}}
		// Only what still counts as read: the answer that brought it can have been taken back since.
		for _, before := range s.Read {
			kept = append(kept, Span{max(r.After, before.After), min(r.Last, before.Last)})
		}
		for _, k := range kept {
			if k.Last <= k.After {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO meeting_read_ranges (instance_id, context_id, after_id, last_read_id) VALUES (?, ?, ?, ?)
				ON CONFLICT (instance_id, context_id, after_id) DO UPDATE SET last_read_id = MAX(last_read_id, excluded.last_read_id)`, reader, s.ID, k.After, k.Last); err != nil {
				return err
			}
		}
	}
	return nil
}
