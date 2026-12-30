package agents

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// The outcome of a turn: it ended, or a request to the model failed.
const (
	turnStopped = "stopped"
	turnFailed  = "failed"
)

// endedTurn is what a session said at the end of its last turn (Turn in contract/errors.json).
type endedTurn struct {
	ID      string      `json:"id"`
	Session string      `json:"session"`
	Name    string      `json:"name"`
	Title   string      `json:"title"`
	Machine turnMachine `json:"machine"`
	Cwd     string      `json:"cwd"`
	EndedAt string      `json:"endedAt"`
	Outcome string      `json:"outcome"`
	Text    string      `json:"text"`
	Sent    []string    `json:"sent"`
}

type turnMachine struct {
	Hostname    string `json:"hostname"`
	Platform    string `json:"platform"`
	Environment string `json:"environment"`
}

// watchTurns sends the kept turns, then each change to them. Agents.mu orders both.
func (a *Agents) watchTurns(w *api.Watch) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	turns, err := a.storage.keptTurns("")
	if err != nil {
		return nil, err
	}
	w.Snapshot(map[string]any{"turns": turns})
	a.turns[w] = true
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.turns, w)
	}, nil
}

func (a *Agents) publishTurn(change map[string]any) {
	for w := range a.turns {
		w.Delta(change)
	}
}

// beginTurn: a prompt began a turn of id. One of the user's own takes back what the last turn
// said; a wake leaves it until the turn it began ends (mu held).
func (a *Agents) beginTurn(client, id string, woken bool, now time.Time) error {
	if !slices.Contains(a.o.Contract.Hook.Clients, client) {
		return nil
	}
	gone, err := a.storage.beginTurn(id, woken, now)
	if err == nil && gone {
		a.publishTurn(map[string]any{"gone": id})
	}
	return err
}

// endTurn keeps what the session said last and tells those who watch (mu held). A failure
// is only logged: the turn has ended all the same.
func (a *Agents) endTurn(client, id string, input map[string]any, outcome string) {
	if !slices.Contains(a.o.Contract.Hook.Clients, client) {
		return
	}
	text, _ := input["last_assistant_message"].(string)
	// A question comes at the end.
	if r := []rune(text); len(r) > a.o.Contract.Hook.Limits.MaxTurnTextChars {
		text = string(r[len(r)-a.o.Contract.Hook.Limits.MaxTurnTextChars:])
	}
	err := a.storage.endTurn(id, text, outcome, a.o.Clock.Now())
	var turns []endedTurn
	if err == nil && len(a.turns) > 0 {
		turns, err = a.storage.keptTurns(id)
	}
	if err != nil {
		a.logErr("end of a turn", err)
	}
	for _, t := range turns {
		a.publishTurn(map[string]any{"turn": t})
	}
}

// beginTurn reports whether it dropped a kept turn.
func (a *conversationStore) beginTurn(id string, woken bool, now time.Time) (bool, error) {
	var gone int64
	if !woken {
		var err error
		if gone, err = store.Affected(a.db().ExecContext(bg, "DELETE FROM session_turns WHERE session_id = ? AND turn_id != ''", id)); err != nil {
			return false, err
		}
	}
	_, err := a.db().ExecContext(bg, "INSERT INTO session_turns (session_id, started_at) VALUES (?1, ?2) ON CONFLICT (session_id) DO UPDATE SET started_at = ?2", id, store.ISO(now))
	return gone > 0, err
}

func (a *conversationStore) endTurn(id, text, outcome string, now time.Time) error {
	_, err := a.db().ExecContext(bg, `
		INSERT INTO session_turns (session_id, started_at, turn_id, ended_at, outcome, text) VALUES (?1, '', ?2, ?3, ?4, ?5)
		ON CONFLICT (session_id) DO UPDATE SET turn_id = ?2, ended_at = ?3, outcome = ?4, text = ?5,
			sent = CASE started_at WHEN '' THEN '[]' ELSE (SELECT json_group_array(id) FROM (
				SELECT id, created_at FROM agent_messages WHERE from_id = ?1 AND created_at >= started_at
				UNION ALL SELECT id, created_at FROM broadcasts WHERE from_id = ?1 AND created_at >= started_at
				ORDER BY created_at)) END`,
		id, uuid.NewString(), store.ISO(now), outcome, text)
	return err
}

// keptTurns lists the ended turns, oldest first, of one session or, with "", of all.
func (a *conversationStore) keptTurns(id string) ([]endedTurn, error) {
	rows, err := a.db().QueryContext(bg, `
		SELECT t.turn_id, s.id, s.name, s.title, s.hostname, s.platform, s.environment, s.cwd, t.ended_at, t.outcome, t.text, t.sent
		FROM session_turns t JOIN session_states s ON s.id = t.session_id
		WHERE t.turn_id != '' AND (?1 = '' OR t.session_id = ?1) ORDER BY t.ended_at, t.rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	turns := []endedTurn{}
	for rows.Next() {
		var t endedTurn
		var sent string
		if err := rows.Scan(&t.ID, &t.Session, &t.Name, &t.Title, &t.Machine.Hostname, &t.Machine.Platform, &t.Machine.Environment, &t.Cwd, &t.EndedAt, &t.Outcome, &t.Text, &sent); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(sent), &t.Sent); err != nil {
			return nil, err
		}
		t.EndedAt = store.Local(t.EndedAt)
		turns = append(turns, t)
	}
	return turns, rows.Err()
}
