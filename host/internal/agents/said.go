package agents

import (
	"database/sql"
	"time"

	"nexus/host/internal/attachments"
	"nexus/host/internal/store"
)

// What the user has of the words and files of a session (said_states).

// saidState is what has become of the words of a turn or of a file that the session sent.
type saidState struct {
	Type  string `json:"type"` // say or file
	ID    string `json:"id"`
	Text  string `json:"text"`
	At    string `json:"at"`
	State string `json:"state"` // sent, received or seen
	// Answered: the user has said something in the conversation since, whatever it is about.
	Answered bool `json:"answered"`
}

// keepSaid keeps that a device has the words of a turn or a file, and that the user has looked at them.
func keepSaid(tx *sql.Tx, id string, seen bool, now time.Time) error {
	var known bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM chat_events WHERE json_extract(payload,'$.turn.id')=?1)
		OR EXISTS(SELECT 1 FROM module_data WHERE module=?2 AND key='meta/'||?1)`, id, attachments.Module).Scan(&known); err != nil {
		return err
	}
	if !known {
		return errEventUnknown
	}
	_, err := tx.Exec("INSERT INTO said_states(id,seen,at) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET seen=MAX(seen,excluded.seen)", id, seen, now.UnixMilli())
	return err
}

// lastSaid has the last words and files of a session. asked: the turn that runs now began with words of the user.
// A file belongs to the turn in which it was sent.
func lastSaid(db *sql.DB, id string, asked bool) ([]saidState, error) {
	rows, err := db.QueryContext(bg, `
		WITH own AS (SELECT seq, payload FROM chat_events WHERE session_id=?1),
		turns AS (SELECT seq, json_extract(payload,'$.turn.id') AS id, json_extract(payload,'$.turn.text') AS text,
			json_extract(payload,'$.turn.endedAt') AS at FROM own WHERE json_extract(payload,'$.turn.id') IS NOT NULL),
		said AS (
			SELECT 'say' AS type, id, text, at, seq FROM turns WHERE text!=''
			UNION ALL
			SELECT 'file', substr(key,6), json_extract(value,'$.filename'), json_extract(value,'$.sentAt'),
				(SELECT MIN(seq) FROM turns WHERE julianday(turns.at)>=julianday(json_extract(value,'$.sentAt')))
			FROM module_data WHERE module=?2 AND key LIKE 'meta/%' AND json_extract(value,'$.session')=?1
				AND json_extract(value,'$.inTurn') IS NULL)
		SELECT said.type, said.id, substr(said.text,1,100), said.at, CASE s.seen WHEN 1 THEN 'seen' WHEN 0 THEN 'received' ELSE 'sent' END,
			said.seq IS NOT NULL AND (?3 OR EXISTS(SELECT 1 FROM own WHERE own.seq>said.seq AND (json_extract(payload,'$.prompt') IS NOT NULL
				OR EXISTS(SELECT 1 FROM json_each(payload,'$.turn.sources') WHERE value IN ('desktop','phone')))))
		FROM said LEFT JOIN said_states s ON s.id=said.id ORDER BY julianday(said.at) DESC, said.seq IS NULL DESC, said.seq DESC LIMIT 5`,
		id, attachments.Module, asked)
	return store.Append([]saidState{}, rows, err, func(rows *sql.Rows) (s saidState, err error) {
		err = rows.Scan(&s.Type, &s.ID, &s.Text, &s.At, &s.State, &s.Answered)
		return s, err
	})
}
