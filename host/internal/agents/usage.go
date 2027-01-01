package agents

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/prices"
	"nexus/host/internal/store"
)

// What the work of the sessions cost and how long it took. The session monitor of each computer reports
// what every response used (UsageReport), the Host itself notes when a session works. Nothing here holds
// what was said.

type usageState struct {
	prices *prices.Table
	since  int64
	// work is the open span of each session that works now.
	work map[string]*workSpan
	// days keeps what has been added up for days that are over.
	days map[string]map[string]*projectDay
}

type workSpan struct {
	row         int64
	turn        string
	seen, saved int64
}

// Open spans are written this often, so that a Host that ends loses no more.
const workSaveMs = 30_000

func (a *Agents) startUsage() error {
	table, err := prices.Load()
	if err != nil {
		return err
	}
	a.usage = usageState{prices: table, work: map[string]*workSpan{}, days: map[string]map[string]*projectDay{}}
	db := a.storage.db()
	if _, err := db.ExecContext(bg, "INSERT INTO usage_start(at) SELECT ? WHERE NOT EXISTS (SELECT 1 FROM usage_start)", a.o.Clock.Now().UnixMilli()); err != nil {
		return err
	}
	return db.QueryRowContext(bg, "SELECT at FROM usage_start").Scan(&a.usage.since)
}

// waitsForUser: the session has asked and does nothing until the user answers (mu held).
func (a *Agents) waitsForUser(id string) bool {
	if s := a.stalls.sessions[id]; s != nil && (s.interrupted || !s.awaiting.IsZero()) {
		return true
	}
	return slices.ContainsFunc(a.approvals.asked, func(p *approval) bool { return p.Session == id && p.hook != nil && p.call.agent == "" })
}

// trackWork notes since when each session works and until when it did, after every event and pulse (mu held).
func (a *Agents) trackWork() error {
	now := a.o.Clock.Now().UnixMilli()
	type state struct{ id, project, status, active string }
	rows, err := a.storage.db().QueryContext(bg, "SELECT id, project, status, last_active_at FROM session_states WHERE status = 'working'")
	working, err := store.Append(nil, rows, err, func(rows *sql.Rows) (state, error) {
		var s state
		return s, rows.Scan(&s.id, &s.project, &s.status, &s.active)
	})
	if err != nil {
		return err
	}
	on := map[string]bool{}
	for _, s := range working {
		if a.waitsForUser(s.id) {
			continue
		}
		on[s.id] = true
		// Without a monitor only an event shows that the session is still there.
		seen := now
		if m := a.monitors[s.id]; m == nil || m.until.IsZero() {
			if at, err := time.Parse(time.RFC3339Nano, s.active); err == nil {
				seen = min(now, at.UnixMilli())
			}
		}
		turn := ""
		if r := a.delivery.runs[s.id]; r != nil {
			turn = r.id
		}
		w := a.usage.work[s.id]
		if w != nil && turn != "" && w.turn != turn {
			if err := a.saveWork(w, now); err != nil {
				return err
			}
			w = nil
		}
		if w == nil {
			result, err := a.storage.db().ExecContext(bg, "INSERT INTO work_spans(session_id,turn_id,project,started,ended) VALUES(?,?,?,?,?)", s.id, turn, s.project, now, now)
			if err != nil {
				return err
			}
			w = &workSpan{turn: turn, seen: now, saved: now}
			if w.row, err = result.LastInsertId(); err != nil {
				return err
			}
			a.usage.work[s.id] = w
		}
		w.seen = max(w.seen, seen)
		if w.seen-w.saved >= workSaveMs {
			if err := a.saveWork(w, w.seen); err != nil {
				return err
			}
		}
	}
	for id, w := range a.usage.work {
		if on[id] {
			continue
		}
		delete(a.usage.work, id)
		// A session that has vanished worked until it was last seen, any other until now.
		end := now
		if s, err := getSession(a.storage.db(), id); err != nil {
			return err
		} else if s == nil || s.Status == "offline" {
			end = w.seen
		}
		if err := a.saveWork(w, end); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agents) saveWork(w *workSpan, until int64) error {
	w.saved = until
	_, err := a.storage.db().ExecContext(bg, "UPDATE work_spans SET ended=max(ended,?) WHERE id=?", until, w.row)
	return err
}

// taskInHand notes from when to when a session has an assigned task. Work on it counts for the
// project of the task when that is a repository some session works in. Without an acceptance it has
// been in hand since the session got to see it.
func taskInHand(tx *sql.Tx, dispatch, session string, accepted bool, now time.Time) error {
	if _, err := tx.Exec(`INSERT INTO task_spans(task_id,dispatch_id,session_id,project,started)
		SELECT t.id,d.id,?2,CASE WHEN EXISTS(SELECT 1 FROM agent_sessions s WHERE s.project=t.project) THEN t.project ELSE '' END,
			CASE WHEN ?4 THEN ?3 ELSE COALESCE((SELECT CAST(ROUND(unixepoch(COALESCE(m.notified_at,m.read_at),'subsec')*1000) AS INTEGER)
				FROM agent_messages m WHERE m.id=d.message_id),?3) END
		FROM task_dispatches d JOIN tasks t ON t.id=d.task_id
		WHERE d.id=?1 AND NOT EXISTS(SELECT 1 FROM task_spans WHERE dispatch_id=?1 AND (ended IS NULL OR NOT ?4))`,
		dispatch, session, now.UnixMilli(), accepted); err != nil || accepted {
		return err
	}
	_, err := tx.Exec("UPDATE task_spans SET ended=? WHERE dispatch_id=? AND ended IS NULL", now.UnixMilli(), dispatch)
	return err
}

type usageRecord struct {
	ID             string  `json:"id"`
	Client         string  `json:"client"`
	Session        string  `json:"session"`
	Model          string  `json:"model"`
	Fast           bool    `json:"fast"`
	Project        *string `json:"project"`
	Began          int64   `json:"began"`
	At             int64   `json:"at"`
	Input          int64   `json:"input"`
	CacheRead      int64   `json:"cacheRead"`
	CacheWrite     int64   `json:"cacheWrite"`
	CacheWriteLong int64   `json:"cacheWriteLong"`
	Output         int64   `json:"output"`
}

// takeUsage stores what a computer reports and answers from when on it has to report (mu held).
// A response can come again, longer or not: the ID tells.
func (a *Agents) takeUsage(client string, input map[string]any) (map[string]any, error) {
	m, err := a.machineOf(input)
	if err != nil || m == nil {
		return nil, err
	}
	computer := a.piMachineKey(m.Hostname, m.Platform, m.Environment)
	var records []usageRecord
	raw, err := json.Marshal(input["usage"])
	if err == nil {
		err = json.Unmarshal(raw, &records)
	}
	if err != nil {
		return nil, api.Errorf("Invalid hook request: input.usage must be as in hook.json")
	}
	err = a.storage.tx(func(tx *sql.Tx) error {
		for _, r := range records {
			if r.ID == "" || r.Session == "" || !slices.Contains(a.o.Contract.Hook.Clients, r.Client) || r.At < a.usage.since {
				continue
			}
			session := sessionKey(r.Client, r.Session)
			project := ""
			if r.Project != nil {
				project = oneLine(*r.Project)
			} else if err := tx.QueryRow("SELECT project FROM agent_sessions WHERE id=?", session).Scan(&project); err != nil && err != sql.ErrNoRows {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO usage_records(id,computer,client,session_id,model,fast,project,began,at,input,cache_read,cache_write,cache_write_long,output)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET began=min(began,excluded.began),at=max(at,excluded.at),input=max(input,excluded.input),
				cache_read=max(cache_read,excluded.cache_read),cache_write=max(cache_write,excluded.cache_write),
				cache_write_long=max(cache_write_long,excluded.cache_write_long),output=max(output,excluded.output)`,
				r.Client+":"+r.ID, computer, r.Client, session, oneLine(r.Model), r.Fast, project, max(a.usage.since, min(r.Began, r.At)), r.At,
				r.Input, r.CacheRead, r.CacheWrite, r.CacheWriteLong, r.Output); err != nil {
				return err
			}
			for at := time.UnixMilli(max(a.usage.since, min(r.Began, r.At))); ; at = at.AddDate(0, 0, 1) {
				delete(a.usage.days, dayOf(at))
				if dayOf(at) >= dayOf(time.UnixMilli(r.At)) {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var after int64
	err = a.storage.db().QueryRowContext(bg, "SELECT COALESCE(max(at),0) FROM usage_records WHERE computer=?", computer).Scan(&after)
	return map[string]any{"after": max(after, a.usage.since)}, err
}

func dayOf(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }

type interval struct{ from, to int64 }

// union is how long at least one of the intervals lasts.
func union(list []interval) int64 {
	slices.SortFunc(list, func(a, b interval) int { return cmp.Compare(a.from, b.from) })
	var total, end int64
	for _, i := range list {
		if from := max(i.from, end); i.to > from {
			total += i.to - from
			end = i.to
		}
	}
	return total
}

// usageSum is time and money. Unpriced: models without a price, whose cost is not in Usd.
type usageSum struct {
	Ms       int64    `json:"ms"`
	Usd      float64  `json:"usd"`
	Unpriced []string `json:"unpriced"`
}

func (s *usageSum) add(o usageSum) {
	s.Ms += o.Ms
	s.cost(o)
}

func (s *usageSum) cost(o usageSum) {
	s.Usd = math.Round((s.Usd+o.Usd)*1e6) / 1e6
	for _, m := range o.Unpriced {
		if !slices.Contains(s.Unpriced, m) {
			s.Unpriced = append(s.Unpriced, m)
		}
	}
}

type modelUse struct {
	Model      string   `json:"model"`
	Usd        *float64 `json:"usd"`
	Input      int64    `json:"input"`
	CacheRead  int64    `json:"cacheRead"`
	CacheWrite int64    `json:"cacheWrite"`
	Output     int64    `json:"output"`
}

type clientUse struct {
	Client string `json:"client"`
	usageSum
	Models []*modelUse `json:"models"`
	busy   []interval
}

type projectDay struct {
	Day string `json:"day"`
	usageSum
	Clients []*clientUse `json:"clients"`
}

func (d *projectDay) client(name string) *clientUse {
	for _, c := range d.Clients {
		if c.Client == name {
			return c
		}
	}
	c := &clientUse{Client: name, usageSum: usageSum{Unpriced: []string{}}, Models: []*modelUse{}}
	d.Clients = append(d.Clients, c)
	return c
}

type storedUse struct {
	session, client, project string
	began                    int64
	prices.Use
}

// usedBetween returns the responses that ended in [from, to).
func (a *Agents) usedBetween(from, to int64, where string, args ...any) ([]storedUse, error) {
	rows, err := a.storage.db().QueryContext(bg, `SELECT session_id,client,project,began,at,model,fast,input,cache_read,cache_write,cache_write_long,output
		FROM usage_records WHERE at>=? AND at<?`+where+" ORDER BY at", append([]any{from, to}, args...)...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (storedUse, error) {
		var u storedUse
		var at int64
		err := rows.Scan(&u.session, &u.client, &u.project, &u.began, &at, &u.Model, &u.Fast, &u.Input, &u.CacheRead, &u.CacheWrite, &u.CacheWriteLong, &u.Output)
		u.At = time.UnixMilli(at)
		return u, err
	})
}

// price returns what u cost as a sum without time.
func (a *Agents) price(u storedUse) usageSum {
	usd, ok := a.usage.prices.Cost(u.Use)
	if !ok {
		name := u.Model
		if name == "" {
			name = "unknown"
		}
		return usageSum{Unpriced: []string{name}}
	}
	return usageSum{Usd: usd}
}

type taskSpan struct {
	task, session, project string
	interval
}

// taskSpans returns when sessions had tasks in hand. One without an end lasts until the task ended or now.
func (a *Agents) taskSpans(where string, args ...any) ([]taskSpan, error) {
	rows, err := a.storage.db().QueryContext(bg, `SELECT s.task_id,s.session_id,s.project,s.started,COALESCE(s.ended,
		(SELECT CASE WHEN t.status IN ('pending','running') THEN ?1 ELSE CAST(ROUND(unixepoch(t.updated_at,'subsec')*1000) AS INTEGER) END FROM tasks t WHERE t.id=s.task_id),s.started) AS until
		FROM task_spans s WHERE `+where+" ORDER BY s.started", append([]any{a.o.Clock.Now().UnixMilli()}, args...)...)
	return store.Append(nil, rows, err, func(rows *sql.Rows) (taskSpan, error) {
		var s taskSpan
		return s, rows.Scan(&s.task, &s.session, &s.project, &s.from, &s.to)
	})
}

// day adds up one local day by project (mu held).
func (a *Agents) day(start time.Time) (map[string]*projectDay, error) {
	key, end := dayOf(start), start.AddDate(0, 0, 1)
	if days := a.usage.days[key]; days != nil {
		return days, nil
	}
	from, to := start.UnixMilli(), end.UnixMilli()
	tasks, err := a.taskSpans("s.project!='' AND s.started<?2 AND COALESCE(s.ended,?2)>?3", to, from)
	if err != nil {
		return nil, err
	}
	bySession := map[string][]taskSpan{}
	for _, t := range tasks {
		bySession[t.session] = append(bySession[t.session], t)
	}
	projects := map[string]*projectDay{}
	project := func(name string) *projectDay {
		if projects[name] == nil {
			projects[name] = &projectDay{Day: key, usageSum: usageSum{Unpriced: []string{}}, Clients: []*clientUse{}}
		}
		return projects[name]
	}
	// Each part of a span counts for the task taken last, or else for the session's own project.
	busy := func(session, client, own string, i interval) {
		i.from, i.to = max(i.from, from), min(i.to, to)
		cuts := []int64{i.from, i.to}
		for _, t := range bySession[session] {
			for _, at := range []int64{t.from, t.to} {
				if at > i.from && at < i.to {
					cuts = append(cuts, at)
				}
			}
		}
		slices.Sort(cuts)
		for n := 1; n < len(cuts); n++ {
			if cuts[n] > cuts[n-1] {
				c := project(projectAt(bySession[session], cuts[n-1], own)).client(client)
				c.busy = append(c.busy, interval{cuts[n-1], cuts[n]})
			}
		}
	}
	rows, err := a.storage.db().QueryContext(bg, "SELECT session_id,project,started,ended FROM work_spans WHERE ended>? AND started<?", from, to)
	type span struct {
		session, project string
		interval
	}
	spans, err := store.Append(nil, rows, err, func(rows *sql.Rows) (span, error) {
		var s span
		return s, rows.Scan(&s.session, &s.project, &s.from, &s.to)
	})
	if err != nil {
		return nil, err
	}
	for _, s := range spans {
		busy(s.session, clientOf(s.session), s.project, s.interval)
	}
	used, err := a.usedBetween(from, to, "")
	if err != nil {
		return nil, err
	}
	// A response that ends after midnight also worked before it.
	late, err := a.usedBetween(to, math.MaxInt64, " AND began<?", to)
	if err != nil {
		return nil, err
	}
	for _, u := range append(slices.Clone(used), late...) {
		busy(u.session, u.client, u.project, interval{u.began, u.At.UnixMilli()})
	}
	for _, u := range used {
		c := project(projectAt(bySession[u.session], u.At.UnixMilli(), u.project)).client(u.client)
		cost := a.price(u)
		c.cost(cost)
		i := slices.IndexFunc(c.Models, func(m *modelUse) bool { return m.Model == u.Model })
		if i < 0 {
			i = len(c.Models)
			c.Models = append(c.Models, &modelUse{Model: u.Model})
		}
		m := c.Models[i]
		m.Input += u.Input
		m.CacheRead += u.CacheRead
		m.CacheWrite += u.CacheWrite + u.CacheWriteLong
		m.Output += u.Output
		if len(cost.Unpriced) == 0 {
			total := cost.Usd
			if m.Usd != nil {
				total += *m.Usd
			}
			m.Usd = &total
		}
	}
	for _, d := range projects {
		var all []interval
		for _, c := range d.Clients {
			all = append(all, c.busy...)
			c.Ms, c.busy = union(c.busy), nil
			d.cost(c.usageSum)
		}
		d.Ms = union(all)
		slices.SortFunc(d.Clients, func(a, b *clientUse) int { return cmp.Or(cmp.Compare(b.Usd, a.Usd), cmp.Compare(a.Client, b.Client)) })
	}
	// Yesterday can still get the end of a span.
	if now := a.o.Clock.Now(); end.AddDate(0, 0, 1).Before(now) {
		a.usage.days[key] = projects
	}
	return projects, nil
}

func projectAt(tasks []taskSpan, at int64, own string) string {
	for _, t := range slices.Backward(tasks) {
		if at >= t.from && at < t.to {
			return t.project
		}
	}
	return own
}

func clientOf(session string) string {
	for i, r := range session {
		if r == ':' {
			return session[:i]
		}
	}
	return session
}

// usageOf answers the usage request of the link (contract/errors.json).
func (a *Agents) usageOf(q api.UsageQuery) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// What runs now counts up to now.
	if err := a.trackWork(); err != nil {
		return nil, err
	}
	for _, w := range a.usage.work {
		if err := a.saveWork(w, w.seen); err != nil {
			return nil, err
		}
	}
	table := a.usage.prices
	out := map[string]any{"since": store.Local(store.ISO(time.UnixMilli(a.usage.since))), "pricesChecked": table.Checked}
	if q.Turn != "" {
		return out, a.usageOfTurn(q.Turn, out)
	}
	if q.Tasks != nil {
		return out, a.usageOfTasks(q.Tasks, out)
	}
	type projectUse struct {
		Project string   `json:"project"`
		Today   usageSum `json:"today"`
		Total   usageSum `json:"total"`
	}
	totals := map[string]*projectUse{}
	days := []*projectDay{}
	now := a.o.Clock.Now().In(time.Local)
	first := time.UnixMilli(a.usage.since).In(time.Local)
	for day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local); dayOf(day) >= dayOf(first); day = day.AddDate(0, 0, -1) {
		projects, err := a.day(day)
		if err != nil {
			return nil, err
		}
		if q.Project != nil {
			if d := projects[*q.Project]; d != nil {
				days = append(days, d)
			}
			continue
		}
		for name, d := range projects {
			p := totals[name]
			if p == nil {
				p = &projectUse{Project: name, Today: usageSum{Unpriced: []string{}}, Total: usageSum{Unpriced: []string{}}}
				totals[name] = p
			}
			p.Total.add(d.usageSum)
			if d.Day == dayOf(now) {
				p.Today.add(d.usageSum)
			}
		}
	}
	if q.Project != nil {
		out["project"], out["days"] = *q.Project, days
		return out, nil
	}
	list := make([]*projectUse, 0, len(totals))
	for _, p := range totals {
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b *projectUse) int {
		return cmp.Or(cmp.Compare(b.Today.Usd, a.Today.Usd), cmp.Compare(b.Total.Usd, a.Total.Usd), cmp.Compare(a.Project, b.Project))
	})
	out["projects"] = list
	return out, nil
}

// worked returns when the session worked in i, by the Host's spans and by its responses.
func (a *Agents) worked(session string, i interval, used []storedUse) ([]interval, error) {
	rows, err := a.storage.db().QueryContext(bg, "SELECT started,ended FROM work_spans WHERE session_id=? AND ended>? AND started<?", session, i.from, i.to)
	list, err := store.Append(nil, rows, err, func(rows *sql.Rows) (interval, error) {
		var s interval
		return s, rows.Scan(&s.from, &s.to)
	})
	for _, u := range used {
		list = append(list, interval{u.began, u.At.UnixMilli()})
	}
	for n := range list {
		list[n] = interval{max(list[n].from, i.from), min(list[n].to, i.to)}
	}
	return list, err
}

// usageOfTasks: when a session has several tasks in hand, each gets an equal part of the cost.
func (a *Agents) usageOfTasks(ids []string, out map[string]any) error {
	tasks := map[string]usageSum{}
	out["tasks"] = tasks
	for _, id := range ids {
		spans, err := a.taskSpans("s.task_id=?2", id)
		if err != nil {
			return err
		}
		sum := usageSum{Unpriced: []string{}}
		var busy []interval
		for _, s := range spans {
			used, err := a.usedBetween(s.from, s.to, " AND session_id=?", s.session)
			if err != nil {
				return err
			}
			others, err := a.taskSpans("s.session_id=?2 AND s.started<?3 AND COALESCE(s.ended,?3)>?4", s.session, s.to, s.from)
			if err != nil {
				return err
			}
			for _, u := range used {
				cost, share := a.price(u), 0
				for _, o := range others {
					if at := u.At.UnixMilli(); at >= o.from && at < o.to {
						share++
					}
				}
				cost.Usd /= float64(max(share, 1))
				sum.cost(cost)
			}
			part, err := a.worked(s.session, s.interval, used)
			if err != nil {
				return err
			}
			busy = append(busy, part...)
		}
		if sum.Ms = union(busy); len(spans) > 0 {
			tasks[id] = sum
		}
	}
	return nil
}

func (a *Agents) usageOfTurn(turn string, out map[string]any) error {
	var session sql.NullString
	var i struct{ from, to sql.NullInt64 }
	if err := a.storage.db().QueryRowContext(bg, "SELECT max(session_id),min(started),max(ended) FROM work_spans WHERE turn_id=?", turn).Scan(&session, &i.from, &i.to); err != nil || !session.Valid {
		out["turn"] = nil
		return err
	}
	used, err := a.usedBetween(i.from.Int64, i.to.Int64+1, " AND session_id=?", session.String)
	if err != nil {
		return err
	}
	sum := usageSum{Unpriced: []string{}}
	for _, u := range used {
		sum.cost(a.price(u))
	}
	busy, err := a.worked(session.String, interval{i.from.Int64, i.to.Int64}, nil)
	sum.Ms = union(busy)
	out["turn"] = sum
	return err
}
