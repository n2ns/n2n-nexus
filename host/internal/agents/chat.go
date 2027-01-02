package agents

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

type chatInput struct {
	MessageID     string   `json:"messageId"`
	Kind          string   `json:"kind"`
	From          string   `json:"from"`
	RequestID     string   `json:"requestId,omitempty"`
	ReplyInWindow bool     `json:"replyInWindow,omitempty"`
	Said          *howSaid `json:"said,omitempty"`
	// Report: the message is the report of a task this session gave out.
	Report bool `json:"report,omitempty"`
}

// howSaid is how the user said the words of a message, and what they belong to. A program of the user gives it.
type howSaid struct {
	Input   string `json:"input"`
	Answers string `json:"answers,omitempty"`
	CallID  string `json:"callId,omitempty"`
}

type turnOrigins struct {
	Sources  []string    `json:"sources"`
	Received []chatInput `json:"received"`
	// UserTurn is there when the user has said nothing in this turn.
	UserTurn *userTurn `json:"userTurn,omitempty"`
}

// userTurn is the last turn before in which the user said something to the session.
type userTurn struct {
	ID       string      `json:"id"`
	Sources  []string    `json:"sources"`
	Received []chatInput `json:"received"`
}

// sentTurn is the turn in which a message to a direct client was written, as far as it had come.
type sentTurn struct {
	ID string `json:"id"`
	turnOrigins
}

type chatRun struct {
	id      string
	started bool
	// check: only the host's question whether the user has decided began the turn. Nobody is shown it.
	check bool
	// noOptions: the session was told once that its question to the user has no choices.
	noOptions bool
	turnOrigins
}

func (d *deliveryState) run(id string) *chatRun {
	if d.runs[id] == nil {
		d.runs[id] = &chatRun{id: uuid.NewString(), turnOrigins: turnOrigins{Received: []chatInput{}}}
	}
	return d.runs[id]
}

func (r *chatRun) source(s string) {
	if !slices.Contains(r.Sources, s) {
		r.Sources = append(r.Sources, s)
	}
}

// Capture inputs at delivery, never by looking for messages with similar times.
// A notification, a prompt and read can all refer to the same message.
func (d *deliveryState) observe(id string, b batch) {
	client, _, _ := strings.Cut(id, ":")
	if b.empty() || !slices.Contains(d.o.Contract.Hook.Clients, client) {
		return
	}
	r := d.run(id)
	if len(b.messages)+len(b.earlier)+len(b.news)+len(b.earlierNews) > 0 ||
		slices.ContainsFunc(b.notices, func(n notice) bool { return n.Data.Type != api.NoticeQuestion && !n.Data.Quiet }) {
		r.check = false
	} else if len(r.Sources) == 0 && slices.ContainsFunc(b.notices, func(n notice) bool { return n.Data.Type == api.NoticeQuestion }) {
		r.check = true
	}
	if len(b.news)+len(b.earlierNews) > 0 {
		r.source("meeting")
	}
	for _, n := range b.notices {
		if n.MeetingID != "" {
			r.source("meeting")
		} else {
			r.source("system")
		}
	}
	for _, m := range b.messages {
		if slices.ContainsFunc(r.Received, func(in chatInput) bool { return in.MessageID == m.ID }) {
			continue
		}
		if err := d.storage.messageOrigin(id, m); err != nil {
			d.o.Logger.Printf("agents: where the work of message %s came from: %v", m.ID, err)
		}
	}
	for _, list := range [][]*message{b.messages, b.earlier} {
		for _, m := range list {
			if m.ReplyInWindow {
				r.source("phone")
			} else {
				r.source("agent")
			}
			if !slices.ContainsFunc(r.Received, func(in chatInput) bool { return in.MessageID == m.ID }) {
				r.Received = append(r.Received, chatInput{m.ID, m.Kind, m.FromID, m.RequestID, m.ReplyInWindow, m.Said, m.Report != nil})
			}
		}
	}
}

// origins is what caused the turn r of id, with the user's last turn when the user has no part in this one.
func (a *conversationStore) origins(id string, r *chatRun) (turnOrigins, error) {
	o := turnOrigins{Sources: r.Sources, Received: r.Received}
	if len(o.Sources) == 0 {
		o.Sources = []string{"unknown"}
	}
	if userSources(o.Sources) {
		return o, nil
	}
	var raw string
	err := a.db().QueryRowContext(bg, "SELECT turn FROM user_turns WHERE session_id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	return o, json.Unmarshal([]byte(raw), &o.UserTurn)
}

// keepUserTurn keeps what the user said in the turn r of id for the turns that go on with it.
func (a *conversationStore) keepUserTurn(id string, r *chatRun) error {
	if r == nil || !userSources(r.Sources) {
		return nil
	}
	received := slices.DeleteFunc(slices.Clone(r.Received), func(in chatInput) bool { return !in.ReplyInWindow })
	raw, err := json.Marshal(userTurn{r.id, r.Sources, received})
	if err != nil {
		return err
	}
	_, err = a.db().ExecContext(bg, "INSERT INTO user_turns(session_id,turn) VALUES(?,?) ON CONFLICT(session_id) DO UPDATE SET turn=excluded.turn", id, string(raw))
	return err
}

// turnOfMessage is the turn in which from writes to the direct clients among to, nil when there is none to tell.
func (a *Agents) turnOfMessage(from *session, to ...*session) (*sentTurn, error) {
	r := a.delivery.runs[from.ID]
	if r == nil || !slices.ContainsFunc(to, func(s *session) bool { return a.isDirect(s.Client) }) {
		return nil, nil
	}
	o, err := a.storage.origins(from.ID, r)
	return &sentTurn{r.id, o}, err
}

type chatPrompt struct {
	ID      string      `json:"id"`
	TurnID  string      `json:"turnId"`
	Session string      `json:"session"`
	Name    string      `json:"name"`
	Title   string      `json:"title"`
	Machine turnMachine `json:"machine"`
	Cwd     string      `json:"cwd"`
	At      string      `json:"at"`
	Text    string      `json:"text"`
}

type chatEvent struct {
	Seq    int64       `json:"seq"`
	Prompt *chatPrompt `json:"prompt,omitempty"`
	Turn   *endedTurn  `json:"turn,omitempty"`
}

func (a *Agents) desktopPrompt(id, text string) error {
	if text == "" {
		return nil
	}
	r := a.delivery.run(id)
	r.source("desktop")
	if err := a.storage.typedOrigin(id); err != nil {
		return err
	}
	s, err := getSession(a.storage.db(), id)
	if err != nil || s == nil {
		return err
	}
	p := chatPrompt{ID: uuid.NewString(), TurnID: r.id, Session: id, Name: s.Name, Title: s.Title, Cwd: s.Cwd,
		Machine: turnMachine{s.Hostname, s.Platform, s.Environment}, Text: text, At: store.Local(store.ISO(a.o.Clock.Now()))}
	a.storage.typed = a.o.Clock.Now()
	a.userSpoke(id, "")
	return a.appendChat(id, chatEvent{Prompt: &p})
}

const chatPageSize = 16

// chatHistoryDays is how long the chat can be read again. The user chose it.
const chatHistoryDays = 3

func (a *Agents) appendChat(id string, event chatEvent) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	var summary bool
	err = a.storage.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("INSERT INTO chat_events(session_id,payload) VALUES (?,?)", id, string(raw))
		if err != nil {
			return err
		}
		if event.Seq, err = res.LastInsertId(); err != nil {
			return err
		}
		summary, err = ownerSummary(tx, event.Turn)
		return err
	})
	if err == nil {
		if summary {
			a.notifyEvents()
		}
		for w := range a.chat {
			w.Delta(map[string]any{"event": event})
		}
	}
	return err
}

// The same lock orders event inserts, the last page and live registration.
func (a *Agents) watchChat(w *api.Watch, after, recent int64) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	db := a.storage.db()
	// last is the number of the newest event there ever was: the numbers go on when none is left.
	var lo, hi, last int64
	if err := db.QueryRowContext(bg, `SELECT COALESCE((SELECT MIN(seq) FROM chat_events),last+1),COALESCE((SELECT MAX(seq) FROM chat_events),last),last
		FROM (SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='chat_events'),0) AS last)`).Scan(&lo, &hi, &last); err != nil {
		return nil, err
	}
	gap := false
	if recent > 0 {
		if err := db.QueryRowContext(bg, "SELECT COALESCE(MIN(seq)-1,?) FROM (SELECT seq FROM chat_events ORDER BY seq DESC LIMIT ?)", last, recent).Scan(&after); err != nil {
			return nil, err
		}
	} else if gap = after < lo-1 || after > last; gap {
		after = lo - 1
	}
	rows, err := db.QueryContext(bg, "SELECT seq,payload FROM chat_events WHERE seq>? ORDER BY seq LIMIT ?", after, chatPageSize)
	events, err := store.Append([]chatEvent{}, rows, err, scanChat)
	if err != nil {
		return nil, err
	}
	if len(events) > 0 {
		after = events[len(events)-1].Seq
	}
	more := after < hi
	w.Snapshot(map[string]any{"events": events, "through": after, "more": more, "gap": gap})
	if more {
		return nil, nil
	}
	a.chat[w] = true
	return func() { a.mu.Lock(); defer a.mu.Unlock(); delete(a.chat, w) }, nil
}

// What other queries read of the chat, so that only this file knows its payload.
const (
	// chatTurns is what sessions said at the end of a turn.
	chatTurns = `(SELECT seq, session_id, json_extract(payload,'$.turn.id') AS id, json_extract(payload,'$.turn.text') AS text,
		json_extract(payload,'$.turn.endedAt') AS at FROM chat_events WHERE json_extract(payload,'$.turn.id') IS NOT NULL)`
	// chatOfUser is where the user said something: a prompt, or a turn that words of theirs began.
	chatOfUser = `(SELECT seq, session_id FROM chat_events WHERE json_extract(payload,'$.prompt') IS NOT NULL
		OR EXISTS(SELECT 1 FROM json_each(payload,'$.turn.sources') WHERE value IN ('desktop','phone')))`
)

// lastPrompts are the last words of the user to a session, oldest first.
func (a *conversationStore) lastPrompts(session string, limit int) ([]string, error) {
	rows, err := a.db().QueryContext(bg, `SELECT text FROM (SELECT seq, json_extract(payload,'$.prompt.text') AS text FROM chat_events
		WHERE session_id = ? AND json_extract(payload,'$.prompt.text') IS NOT NULL ORDER BY seq DESC LIMIT ?) ORDER BY seq`, session, limit)
	return store.Append([]string{}, rows, err, store.ScanString)
}

func scanChat(rows *sql.Rows) (chatEvent, error) {
	var seq int64
	var raw []byte
	var e chatEvent
	if err := rows.Scan(&seq, &raw); err != nil {
		return e, err
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, err
	}
	e.Seq = seq
	if e.Turn != nil {
		// Older ones were kept without.
		e.Turn.Type, e.Turn.Way = "say", "text"
	}
	return e, nil
}

// chatHistory is a page of what one session and the user said, before a number or up to now.
func (a *Agents) chatHistory(session string, before int64, limit int) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rows, err := a.storage.db().QueryContext(bg, "SELECT seq,payload FROM chat_events WHERE session_id=?1 AND (?2=0 OR seq<?2) ORDER BY seq DESC LIMIT ?3", session, before, limit+1)
	events, err := store.Append([]chatEvent{}, rows, err, scanChat)
	if err != nil {
		return nil, err
	}
	more := len(events) > limit
	if more {
		events = events[:limit]
	}
	slices.Reverse(events)
	return map[string]any{"events": events, "more": more}, nil
}
