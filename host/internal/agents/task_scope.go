package agents

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
	"nexus/host/internal/taskdispatch"
)

// relatedMax is how many related tasks a receipt and an assignment message list.
const relatedMax = 10

// relatedTask is an unfinished task of the same project, as the receipt of assign_task lists it.
type relatedTask struct {
	TaskID    string   `json:"taskId"`
	Title     string   `json:"title"`
	Assignee  string   `json:"assignee,omitempty"`
	Writes    []string `json:"writes,omitempty"`
	UpdatedAt string   `json:"updated_at"`
	known     bool     // writes is registered
}

func (t relatedTask) String() string {
	who, writes := "not assigned", "files not given"
	if t.Assignee != "" {
		who = "with " + t.Assignee
	}
	if t.known {
		writes = "writes " + strings.Join(t.Writes, ", ")
	}
	return fmt.Sprintf("- %s %q, %s, %s, last updated %s", t.TaskID, t.Title, who, writes, t.UpdatedAt)
}

func relatedLines(list []relatedTask, project string) string {
	lines := make([]string, 0, relatedMax+1)
	for _, t := range list[:min(len(list), relatedMax)] {
		lines = append(lines, t.String())
	}
	if more := len(list) - relatedMax; more > 0 {
		lines = append(lines, fmt.Sprintf("- and %d more: list_tasks({project: %q})", more, project))
	}
	return strings.Join(lines, "\n")
}

// writePaths cleans the paths a task registers: with "/", without "./", a trailing "/" and duplicates.
func writePaths(paths []string) ([]string, error) {
	clean := []string{}
	for _, given := range paths {
		p := path.Clean(strings.ReplaceAll(strings.TrimSpace(given), `\`, "/"))
		if strings.TrimSpace(given) == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") ||
			(len(p) > 1 && p[1] == ':') || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsAny(p, "*?") {
			return nil, api.Errorf("writes takes files and directories relative to the root of the repository, without wildcards (a directory covers all in it, \".\" the whole repository): '%s' is not one.", given)
		}
		if !slices.Contains(clean, p) {
			clean = append(clean, p)
		}
	}
	return clean, nil
}

// overlap: a path of a is one of b, or one holds the other.
func overlap(a, b []string) bool {
	holds := func(dir, p string) bool { return dir == "." || dir == p || strings.HasPrefix(p, dir+"/") }
	return slices.ContainsFunc(a, func(x string) bool {
		return slices.ContainsFunc(b, func(y string) bool { return holds(x, y) || holds(y, x) })
	})
}

// taskScope is what is registered for a task and the unfinished work of its project that may touch the same files.
type taskScope struct {
	project  string
	overlaps []relatedTask // its writes and theirs meet
	related  []relatedTask // overlaps, and those where its files or theirs are not known
}

func (a *conversationStore) scopeOf(q querier, taskID string, now time.Time) (taskScope, error) {
	var s taskScope
	var own sql.NullString
	if err := q.QueryRowContext(bg, "SELECT project, writes FROM tasks WHERE id = ?", taskID).Scan(&s.project, &own); err != nil {
		return s, err
	}
	var writes []string
	if own.Valid {
		if err := json.Unmarshal([]byte(own.String), &writes); err != nil {
			return s, err
		}
	}
	if s.project == "" || (own.Valid && len(writes) == 0) {
		return s, nil
	}
	rows, err := q.QueryContext(bg, `SELECT t.id,
		CASE WHEN json_valid(t.metadata) THEN COALESCE(json_extract(t.metadata, '$.title'), '') ELSE '' END,
		COALESCE(s.name, d.assignee_name, ''), t.writes, t.updated_at
		FROM tasks t LEFT JOIN task_dispatches d ON `+taskdispatch.Current+`
		LEFT JOIN session_states s ON s.id = d.assignee_id
		WHERE t.project = ? AND t.id <> ? AND t.status IN ('pending', 'running')
			AND COALESCE(`+taskdispatch.Deadline+` > ?, 1) AND COALESCE(t.writes, '') <> '[]'
		ORDER BY t.created_at DESC, t.rowid DESC`, s.project, taskID, now.UnixMilli())
	others, err := store.Append(nil, rows, err, func(rows *sql.Rows) (relatedTask, error) {
		var t relatedTask
		var registered sql.NullString
		if err := rows.Scan(&t.TaskID, &t.Title, &t.Assignee, &registered, &t.UpdatedAt); err != nil {
			return t, err
		}
		t.UpdatedAt, t.known = store.Local(t.UpdatedAt), registered.Valid
		if t.known {
			return t, json.Unmarshal([]byte(registered.String), &t.Writes)
		}
		return t, nil
	})
	if err != nil {
		return s, err
	}
	var unclear []relatedTask
	for _, t := range others {
		if own.Valid && t.known {
			if overlap(writes, t.Writes) {
				s.overlaps = append(s.overlaps, t)
			}
		} else {
			unclear = append(unclear, t)
		}
	}
	s.related = append(slices.Clone(s.overlaps), unclear...)
	return s, nil
}

// unchecked refuses an assignment whose files another unfinished task writes too,
// until the caller names every such task in checked.
func (s taskScope) unchecked(checked []string) error {
	if !slices.ContainsFunc(s.overlaps, func(t relatedTask) bool { return !slices.Contains(checked, t.TaskID) }) {
		return nil
	}
	ids := make([]string, len(s.overlaps))
	for i, t := range s.overlaps {
		ids[i] = t.TaskID
	}
	all, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return api.Errorf("Not assigned, nothing was sent: unfinished work in project '%s' writes the same files.\n%s\n"+
		"Check who does what: wait for that work, give both to one conversation, or change writes. "+
		"Only when you have checked that they can go on together, call again with checkedTaskIds: %s. Repeating the same call is refused again.",
		s.project, relatedLines(s.overlaps, s.project), all)
}

// note is what the assignment message says of the related work, "" when there is none.
func (s taskScope) note() string {
	if len(s.related) == 0 {
		return ""
	}
	return fmt.Sprintf("\n\n[n2n-nexus] Unfinished work in project '%s' that may touch the same files (get_task shows each):\n%s\n"+
		"Before you change files one of them may change, ask the sender who does it.", s.project, relatedLines(s.related, s.project))
}

// addRelated puts the related work into the receipt.
func (r *assignmentReceipt) addRelated(s taskScope) {
	r.Related = s.related[:min(len(s.related), relatedMax)]
	r.RelatedCount = len(s.related)
}
