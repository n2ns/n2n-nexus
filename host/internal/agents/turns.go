package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// The outcome of a turn: it ended, or a request to the model failed.
const (
	turnStopped   = "stopped"
	turnFailed    = "failed"
	meetingMember = "member"
	meetingSeat   = "seat"
)

// endedTurn is what a session said at the end of its last turn (Turn in contract/errors.json).
type endedTurn struct {
	turnOrigins
	ID          string      `json:"id"`
	Type        string      `json:"type"`
	Way         string      `json:"way"`
	Session     string      `json:"session"`
	Name        string      `json:"name"`
	Title       string      `json:"title"`
	Machine     turnMachine `json:"machine"`
	Cwd         string      `json:"cwd"`
	EndedAt     string      `json:"endedAt"`
	Outcome     string      `json:"outcome"`
	Text        string      `json:"text"`
	Images      []turnImage `json:"images,omitempty"`
	Sent        []string    `json:"sent"`
	MeetingRole string      `json:"meetingRole,omitempty"`
}

// turnImage is a local image the text links to. Without AttachmentID it could not be sent.
type turnImage struct {
	Name         string `json:"name"`
	AttachmentID string `json:"attachmentId,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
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
	snapshot, err := a.storage.keptTurns("")
	if err != nil {
		return nil, err
	}
	w.Snapshot(snapshot)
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
	r := a.delivery.run(id)
	gone, err := a.storage.beginTurn(id, woken, r.started, now)
	if err == nil {
		r.started = true
	}
	if err == nil && gone {
		a.publishTurn(map[string]any{"gone": id})
	}
	return err
}

// publishImages publishes the uploads that a Stop names, before mu is taken: each is decoded.
func (a *Agents) publishImages(ctx context.Context, client string, input map[string]any) []turnImage {
	session, _ := input["session_id"].(string)
	list, _ := input["images"].([]any)
	if input["hook_event_name"] != "Stop" || session == "" || len(list) == 0 {
		return nil
	}
	s, err := getSession(a.storage.db(), sessionKey(client, session))
	if err != nil || s == nil {
		a.logErr("images of a turn", err)
		return nil
	}
	var images []turnImage
	for _, raw := range list {
		given, _ := raw.(map[string]any)
		name, _ := given["name"].(string)
		filename, _ := given["filename"].(string)
		image := turnImage{Name: name}
		if id, _ := given["attachmentId"].(string); id != "" {
			file, err := a.o.Attachments.PublishInTurn(ctx, id, s.ID, s.Name, filename)
			if err == nil && strings.HasPrefix(file.MIME, "image/") {
				image.AttachmentID, image.Width, image.Height = id, file.Width, file.Height
			}
			a.logErr("image of a turn", err)
		}
		images = append(images, image)
	}
	return images
}

// endTurn keeps what the session said last and tells those who watch (mu held). A failure
// is only logged: the turn has ended all the same. goesOn: a held Stop begins the next one.
func (a *Agents) endTurn(client, id string, input map[string]any, outcome string, goesOn bool) {
	if !slices.Contains(a.o.Contract.Hook.Clients, client) {
		return
	}
	text, _ := input["last_assistant_message"].(string)
	images, _ := input["images"].([]turnImage)
	// A question comes at the end.
	if r := []rune(text); len(r) > a.o.Contract.Hook.Limits.MaxTurnTextChars {
		text = string(r[len(r)-a.o.Contract.Hook.Limits.MaxTurnTextChars:])
	}
	// A wake can reach Stop without UserPromptSubmit. Its next prompt
	// belongs to a new turn, even inside the wake window.
	delete(a.delivery.wokenAt, id)
	role := a.delivery.meetingTurns[id]
	delete(a.delivery.meetingTurns, id)
	r := a.delivery.run(id)
	delete(a.delivery.runs, id)
	if r.check && slices.Equal(r.Sources, []string{"system"}) {
		a.endCheck(id, input, outcome, goesOn)
		return
	}
	a.logErr("words of the user", a.storage.keepUserTurn(id, r))
	err := a.storage.endTurn(id, text, images, outcome, role, r, a.o.Clock.Now())
	var snapshot turnSnapshot
	if err == nil {
		snapshot, err = a.storage.keptTurns(id)
	}
	if err != nil {
		a.logErr("end of a turn", err)
	}
	for _, t := range snapshot.Turns {
		a.logErr("chat history", a.appendChat(id, chatEvent{Turn: &t}))
		a.publishTurn(map[string]any{"turn": t})
		running, known := input["running"].([]any)
		by, _ := input["hook_event_name"].(string)
		switch {
		case input["ended_by"] != nil:
			by = fmt.Sprintf("%s, ended by %v", by, input["ended_by"])
		case by == "":
			by = "a Stop that did not arrive"
		case goesOn:
			by += " held for new input"
		}
		a.o.Logger.Printf("agents: turn %s of %s %s by %s, caused by %s", t.ID, id, t.Outcome, by, strings.Join(t.Sources, "+"))
		a.stoppedWork(&t, running, known, goesOn, usedUpQuota(input))
	}
}

// endCheck ends a turn in which the session only said whether the user has decided: what it said before
// stays its last turn, and decides whether the work is done (mu held).
func (a *Agents) endCheck(id string, input map[string]any, outcome string, goesOn bool) {
	_, err := a.storage.db().ExecContext(bg, "UPDATE session_turns SET started_at='',pending_sent='[]' WHERE session_id=?", id)
	if err == nil && outcome == turnFailed {
		_, err = a.storage.db().ExecContext(bg, "UPDATE user_events SET asked=2 WHERE session_id=? AND asked=3", id)
	}
	var kept turnSnapshot
	if err == nil {
		kept, err = a.storage.keptTurns(id)
	}
	a.logErr("end of a check", err)
	running, known := input["running"].([]any)
	for _, t := range kept.Turns {
		a.o.Logger.Printf("agents: %s said whether its question is settled; turn %s stays its last", id, t.ID)
		a.stoppedWork(&t, running, known, goesOn, usedUpQuota(input))
	}
}

// turnEnded tells whether the last turn that the host saw has ended.
func (a *conversationStore) turnEnded(id string) (ended bool, err error) {
	err = a.db().QueryRowContext(bg, "SELECT EXISTS(SELECT 1 FROM session_turns WHERE session_id=? AND started_at='')", id).Scan(&ended)
	return ended, err
}

// beginTurn reports whether it dropped a kept turn.
func (a *conversationStore) beginTurn(id string, woken, continuing bool, now time.Time) (bool, error) {
	var gone int64
	if !woken {
		var err error
		if gone, err = store.Affected(a.db().ExecContext(bg, "DELETE FROM session_turns WHERE session_id = ? AND turn_id != ''", id)); err != nil {
			return false, err
		}
	}
	_, err := a.db().ExecContext(bg, `INSERT INTO session_turns (session_id, started_at) VALUES (?1, ?2)
        ON CONFLICT (session_id) DO UPDATE SET started_at = ?2,
        pending_sent = CASE WHEN ?3 THEN pending_sent ELSE '[]' END`, id, store.ISO(now), continuing)
	return gone > 0, err
}

func (a *conversationStore) endTurn(id, text string, images []turnImage, outcome, role string, r *chatRun, now time.Time) error {
	if images == nil {
		images = []turnImage{}
	}
	pictures, err := json.Marshal(images)
	if err != nil {
		return err
	}
	causes, err := a.origins(id, r)
	if err != nil {
		return err
	}
	origins, err := json.Marshal(causes)
	if err != nil {
		return err
	}
	_, err = a.db().ExecContext(bg, `
		INSERT INTO session_turns (session_id, started_at, turn_id, ended_at, outcome, text, meeting_role, origins, images) VALUES (?1, '', ?2, ?3, ?4, ?5, ?6, ?7, ?8)
		ON CONFLICT (session_id) DO UPDATE SET turn_id = ?2, ended_at = ?3, outcome = ?4, text = ?5, meeting_role = ?6, origins = ?7, images = ?8,
			prior_turn = CASE
				WHEN ?6 = '' OR turn_id = '' THEN NULL
				WHEN meeting_role != '' THEN prior_turn
				ELSE json_patch(origins, json_object('id',turn_id,'endedAt',ended_at,'outcome',outcome,'text',text,'images',json(images),
				                 'sent',json(sent),'meetingRole',meeting_role)) END,
			sent = pending_sent, pending_sent = '[]', started_at = ''`,
		id, r.id, store.ISO(now), outcome, text, role, string(origins), string(pictures))
	return err
}

type turnSnapshot struct {
	Turns      []endedTurn `json:"turns"`
	PriorTurns []endedTurn `json:"priorTurns,omitempty"`
}

// keptTurns lists the ended turns, oldest first, of one session or, with "", of all.
func (a *conversationStore) keptTurns(id string) (turnSnapshot, error) {
	snapshot := turnSnapshot{Turns: []endedTurn{}}
	rows, err := a.db().QueryContext(bg, `
		SELECT t.turn_id, s.id, s.name, s.title, s.hostname, s.platform, s.environment, s.cwd, t.ended_at, t.outcome, t.text, t.images, t.sent, t.meeting_role, t.origins,
			CASE WHEN ?1 = '' THEN COALESCE(t.prior_turn, '') ELSE '' END
		FROM session_turns t JOIN session_states s ON s.id = t.session_id
		WHERE t.turn_id != '' AND (?1 = '' OR t.session_id = ?1) ORDER BY t.ended_at, t.rowid`, id)
	if err != nil {
		return turnSnapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var t endedTurn
		var images, sent, prior, origins string
		if err := rows.Scan(&t.ID, &t.Session, &t.Name, &t.Title, &t.Machine.Hostname, &t.Machine.Platform, &t.Machine.Environment, &t.Cwd, &t.EndedAt, &t.Outcome, &t.Text, &images, &sent, &t.MeetingRole, &origins, &prior); err != nil {
			return turnSnapshot{}, err
		}
		if err := json.Unmarshal([]byte(sent), &t.Sent); err != nil {
			return turnSnapshot{}, err
		}
		if err := json.Unmarshal([]byte(images), &t.Images); err != nil {
			return turnSnapshot{}, err
		}
		if err := json.Unmarshal([]byte(origins), &t.turnOrigins); err != nil {
			return turnSnapshot{}, err
		}
		t.Type, t.Way = "say", "text"
		t.EndedAt = store.Local(t.EndedAt)
		snapshot.Turns = append(snapshot.Turns, t)
		if prior != "" {
			// Both turns have the same session profile. Decode the lists into their own slices.
			previous := t
			previous.Sent, previous.Images = nil, nil
			previous.turnOrigins = turnOrigins{Sources: []string{"unknown"}, Received: []chatInput{}}
			if err := json.Unmarshal([]byte(prior), &previous); err != nil {
				return turnSnapshot{}, err
			}
			previous.EndedAt = store.Local(previous.EndedAt)
			snapshot.PriorTurns = append(snapshot.PriorTurns, previous)
		}
	}
	return snapshot, rows.Err()
}
