package agents

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// handoff is a handoff as save_handoff and read_handoff return it.
type handoff struct {
	ID        string     `json:"handoffId"`
	Project   string     `json:"project"`
	Topic     string     `json:"topic"`
	Status    string     `json:"status"`
	Author    handoffBy  `json:"author"`
	Taker     *handoffBy `json:"taker,omitempty"`
	TakenAt   string     `json:"taken_at,omitempty"`
	CreatedAt string     `json:"created_at"`
	UpdatedAt string     `json:"updated_at"`
	Content   string     `json:"content,omitempty"`
}

type handoffBy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *conversationStore) queryHandoffs(q querier, cond string, args ...any) ([]handoff, error) {
	rows, err := q.QueryContext(bg, `SELECT id, project, topic, status, author_id, author_name, taker_id, taker_name,
		COALESCE(taken_at, ''), created_at, updated_at, content FROM handoffs WHERE `+cond+` ORDER BY updated_at DESC, rowid DESC`, args...)
	return store.Append([]handoff{}, rows, err, func(rows *sql.Rows) (handoff, error) {
		var h handoff
		var taker handoffBy
		err := rows.Scan(&h.ID, &h.Project, &h.Topic, &h.Status, &h.Author.ID, &h.Author.Name, &taker.ID, &taker.Name,
			&h.TakenAt, &h.CreatedAt, &h.UpdatedAt, &h.Content)
		if taker.ID != "" {
			h.Taker = &taker
		}
		h.TakenAt, h.CreatedAt, h.UpdatedAt = store.Local(h.TakenAt), store.Local(h.CreatedAt), store.Local(h.UpdatedAt)
		return h, err
	})
}

func (a *conversationStore) setProject(id, project string) error {
	_, err := a.db().ExecContext(bg, "UPDATE agent_sessions SET project = ? WHERE id = ?", project, id)
	return err
}

// projectOf is the repository the session works in, "" when it is not known.
func (a *conversationStore) projectOf(sessionID string) (string, error) {
	var project string
	err := a.db().QueryRowContext(bg, "SELECT project FROM agent_sessions WHERE id = ?", sessionID).Scan(&project)
	return project, err
}

// waitingHandoffs is the line that tells a new conversation what nobody has taken
// over in its project, "" when there is nothing or the project is not known.
func (a *conversationStore) waitingHandoffs(sessionID string) (string, error) {
	project, err := a.projectOf(sessionID)
	if err != nil || project == "" {
		return "", err
	}
	list, err := a.queryHandoffs(a.db(), "project = ? AND status = 'open' AND author_id <> ?", project, sessionID)
	if err != nil || len(list) == 0 {
		return "", err
	}
	var topics []string
	for i, h := range list {
		if i == a.hook.Limits.NotifyListLimit {
			topics = append(topics, fmt.Sprintf("and %d more", len(list)-i))
			break
		}
		topics = append(topics, fmt.Sprintf("%q (%.10s)", h.Topic, h.UpdatedAt))
	}
	return fmt.Sprintf(a.hook.Texts.HandoffsWaiting, project, strings.Join(topics, ", ")), nil
}

type saveHandoffArgs struct {
	HandoffID string `json:"handoffId"`
	Project   string `json:"project"`
	Topic     string `json:"topic"`
	Content   string `json:"content"`
	Status    string `json:"status"`
	TakeOver  bool   `json:"takeOver"`
}

func (a *Agents) toolSaveHandoff(c api.Call, args saveHandoffArgs) (any, error) {
	self, err := a.resolveConversation(c)
	if err != nil {
		return nil, err
	}
	project, topic := strings.TrimSpace(args.Project), oneLine(args.Topic)
	if args.HandoffID != "" {
		if args.Project != "" || args.Topic != "" {
			return nil, api.Errorf("handoffId names the handoff: omit project and topic.")
		}
		if strings.TrimSpace(args.Content) == "" && (args.Status == "" || args.Status == "open") {
			return nil, api.Errorf("Give the new content, or status taken or done.")
		}
	} else {
		if topic == "" || strings.TrimSpace(args.Content) == "" {
			return nil, api.Errorf("Give the topic and the content of a new handoff, or the handoffId of an existing one.")
		}
		if args.Status != "" && args.Status != "open" {
			return nil, api.Errorf("status taken and done are for an existing handoff: give its handoffId.")
		}
		if project == "" {
			if project, err = a.storage.projectOf(self.ID); err != nil {
				return nil, err
			}
		}
		if project == "" {
			return nil, api.Errorf("Give project, the name of the repository: this conversation is in none that the host knows.")
		}
	}
	saved, err := a.storage.saveHandoff(self, args, project, topic, a.o.Clock.Now())
	if err == nil && args.Status == "taken" {
		err = a.replacementTook(self, saved.ID)
	}
	return saved, err
}

func (a *conversationStore) saveHandoff(self *session, args saveHandoffArgs, project, topic string, now time.Time) (handoff, error) {
	var saved handoff
	err := a.tx(func(tx *sql.Tx) error {
		cond, values := "id = ?", []any{args.HandoffID}
		if args.HandoffID == "" {
			cond, values = "project = ? AND topic = ? AND status <> 'done'", []any{project, topic}
		}
		found, err := a.queryHandoffs(tx, cond, values...)
		if err != nil {
			return err
		}
		name, at := cmp.Or(self.Title, self.Name), store.ISO(now)
		id := args.HandoffID
		if len(found) == 0 {
			if id != "" {
				return api.Errorf("Handoff '%s' not found.", id)
			}
			id = "handoff_" + store.CompactTime(now) + "_" + store.RandomSuffix()
			if _, err := tx.ExecContext(bg, `INSERT INTO handoffs (id, project, topic, content, status, author_id, author_name, created_at, updated_at)
				VALUES (?, ?, ?, ?, 'open', ?, ?, ?, ?)`, id, project, topic, args.Content, self.ID, name, at, at); err != nil {
				return err
			}
		} else {
			h := found[0]
			id = h.ID
			own := h.Author.ID == self.ID || (h.Taker != nil && h.Taker.ID == self.ID)
			switch {
			case h.Status == "done":
				return api.Errorf("Handoff '%s' is done. Save a new one.", id)
			case h.Taker != nil && h.Taker.ID != self.ID && !args.TakeOver:
				return api.Errorf("%s (%s) took over \"%s\" (%s) at %s. Tell your user; only when they want it changed or taken over here all the same, call again with handoffId and takeOver: true.",
					h.Taker.Name, h.Taker.ID, h.Topic, id, h.TakenAt)
			case args.HandoffID == "" && !own:
				return api.Errorf("%s (%s) already saved a handoff \"%s\" in project '%s' at %s. Read it with read_handoff({handoffId: \"%s\"}), then save with that handoffId to replace it, or choose another topic.",
					h.Author.Name, h.Author.ID, h.Topic, project, h.UpdatedAt, id)
			}
			switch {
			case args.Content == "": // taken or done: the text stays
				_, err = tx.ExecContext(bg, "UPDATE handoffs SET status = ?, updated_at = ? WHERE id = ?", args.Status, at, id)
			default:
				_, err = tx.ExecContext(bg, `UPDATE handoffs SET status = ?, content = ?, author_id = ?, author_name = ?,
					taker_id = '', taker_name = '', taken_at = NULL, updated_at = ? WHERE id = ?`,
					cmp.Or(args.Status, "open"), args.Content, self.ID, name, at, id)
			}
			if err == nil && args.Status == "taken" {
				_, err = tx.ExecContext(bg, "UPDATE handoffs SET taker_id = ?, taker_name = ?, taken_at = ? WHERE id = ?", self.ID, name, at, id)
			}
			if err != nil {
				return err
			}
		}
		list, err := a.queryHandoffs(tx, "id = ?", id)
		if err == nil && len(list) == 0 {
			err = errors.New("the saved handoff is missing")
		}
		if err != nil {
			return err
		}
		saved = list[0]
		saved.Content = "" // the caller has it
		return nil
	})
	return saved, err
}

type readHandoffArgs struct {
	HandoffID string `json:"handoffId"`
	Project   string `json:"project"`
}

// toolReadHandoff changes nothing: reading does not take a handoff over.
func (a *Agents) toolReadHandoff(c api.Call, args readHandoffArgs) (any, error) {
	project := strings.TrimSpace(args.Project)
	if args.HandoffID != "" {
		list, err := a.storage.queryHandoffs(a.storage.db(), "id = ?", args.HandoffID)
		if err == nil && len(list) == 0 {
			err = api.Errorf("Handoff '%s' not found.", args.HandoffID)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"handoffs": list}, nil
	}
	if project == "" {
		self, err := a.resolveConversation(c)
		if err != nil {
			return nil, err
		}
		if project, err = a.storage.projectOf(self.ID); err != nil {
			return nil, err
		}
	}
	list, err := a.storage.queryHandoffs(a.storage.db(), "status <> 'done' AND (? = '' OR project = ?)", project, project)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"handoffs": list}
	if project != "" {
		result["project"] = project
	}
	// The whole text only when it is clear which one is meant.
	if project == "" || len(list) != 1 {
		for i := range list {
			list[i].Content = ""
		}
	}
	return result, nil
}
