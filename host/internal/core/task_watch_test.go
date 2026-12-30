package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// taskView keeps a task list from the frames of a link, as a client does.
type taskView struct {
	h      *harness
	close  func()
	limit  int
	frames chan map[string]any
	tasks  map[string]map[string]any
}

func (h *harness) openLink() (*api.Link, chan map[string]any) {
	h.t.Helper()
	frames := make(chan map[string]any, 1000)
	l := h.srv.OpenLink("address:watch", func(_ context.Context, frame any) error {
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		var f map[string]any
		if err := json.Unmarshal(raw, &f); err != nil {
			return err
		}
		frames <- f
		return nil
	})
	return l, frames
}

func (h *harness) nextFrame(frames chan map[string]any) map[string]any {
	h.t.Helper()
	select {
	case f := <-frames:
		return f
	case <-time.After(5 * time.Second):
		h.t.Fatal("no frame")
		return nil
	}
}

func (h *harness) watchTasks(limit int) *taskView {
	h.t.Helper()
	l, frames := h.openLink()
	v := &taskView{h: h, close: sync.OnceFunc(l.Close), limit: limit, frames: frames, tasks: map[string]map[string]any{}}
	h.t.Cleanup(v.close)
	request := `{"id":7,"watchTasks":{}}`
	if limit > 0 {
		request = fmt.Sprintf(`{"id":7,"watchTasks":{"limit":%d}}`, limit)
	}
	if err := l.Receive([]byte(request)); err != nil {
		h.t.Fatal(err)
	}
	f := h.nextFrame(frames)
	if f["id"] != 7.0 || f["status"] != 200.0 {
		h.t.Fatalf("snapshot %v", f)
	}
	for _, t := range f["body"].(map[string]any)["tasks"].([]any) {
		v.put(t)
	}
	return v
}

func (v *taskView) put(t any) {
	task := t.(map[string]any)
	v.tasks[task["id"].(string)] = task
}

func (v *taskView) list() []any {
	args := map[string]any{}
	if v.limit > 0 {
		args["limit"] = v.limit
	}
	return v.h.ok("list_tasks", args, "")["tasks"].([]any)
}

// delta applies the next frame and returns the sorted ids it named.
func (v *taskView) delta() (upsert, removed []string) {
	v.h.t.Helper()
	d, ok := v.h.nextFrame(v.frames)["taskDelta"].(map[string]any)
	if !ok {
		v.h.t.Fatal("not a delta")
	}
	for _, t := range d["upsert"].([]any) {
		v.put(t)
		upsert = append(upsert, t.(map[string]any)["id"].(string))
	}
	for _, id := range d["removed"].([]any) {
		delete(v.tasks, id.(string))
		removed = append(removed, id.(string))
	}
	slices.Sort(upsert)
	slices.Sort(removed)
	return upsert, removed
}

func (v *taskView) same() bool {
	list := v.list()
	if len(list) != len(v.tasks) {
		return false
	}
	for _, t := range list {
		if !reflect.DeepEqual(t, any(v.tasks[t.(map[string]any)["id"].(string)])) {
			return false
		}
	}
	return true
}

// expect: the next delta names exactly these, and the view then equals list_tasks.
func (v *taskView) expect(upsert, removed []string) {
	v.h.t.Helper()
	slices.Sort(upsert)
	slices.Sort(removed)
	gotUpsert, gotRemoved := v.delta()
	if !slices.Equal(gotUpsert, upsert) || !slices.Equal(gotRemoved, removed) {
		v.h.t.Fatalf("delta upsert %v removed %v, want %v and %v", gotUpsert, gotRemoved, upsert, removed)
	}
	if !v.same() {
		v.h.t.Fatalf("view %v, list %v", v.tasks, v.list())
	}
}

func (v *taskView) quiet() {
	v.h.t.Helper()
	select {
	case f := <-v.frames:
		v.h.t.Fatalf("unexpected frame %v", f)
	case <-time.After(100 * time.Millisecond):
	}
}

func (h *harness) newTask(args map[string]any) string {
	h.t.Helper()
	return h.ok("create_task", args, "")["task_id"].(string)
}

// dispatch gives a task an assignment, which the agents package does in a host.
func (h *harness) dispatch(task string) {
	h.t.Helper()
	h.exec(`INSERT INTO task_dispatches (id, task_id, previous_id, owner_id, owner_name, assignee_id, assignee_name, brief, message_id, updated_at)
		VALUES ('d', ?, '', 'codex:o', 'owner', 'codex:a', 'assignee', 'work', 'm', ?)`, task, store.ISO(h.clock.Now()))
}

func TestWatchTasks(t *testing.T) {
	h := newHarness(t)
	m := h.startMeeting("m", "x")
	a := h.newTask(map[string]any{"metadata": map[string]any{"title": "a"}, "source_meeting_id": m})
	h.clock.Set(start.Add(time.Second))
	all, two := h.watchTasks(0), h.watchTasks(2)
	if !all.same() || !two.same() {
		t.Fatal("snapshots differ from list_tasks")
	}
	b := h.newTask(map[string]any{})
	all.expect([]string{b}, nil)
	two.expect([]string{b}, nil)
	h.clock.Set(start.Add(2 * time.Second))
	// The third task pushes the oldest out of the smaller list.
	c := h.newTask(map[string]any{})
	all.expect([]string{c}, nil)
	two.expect([]string{c}, []string{a})

	// The second link no longer shows this task.
	h.ok("update_task", map[string]any{"taskId": a, "status": "running", "progress": 0.5}, "")
	all.expect([]string{a}, nil)
	h.ok("cancel_task", map[string]any{"taskId": c}, "")
	all.expect([]string{c}, nil)
	two.expect([]string{c}, nil)

	// Calls that change nothing, fail or do not concern tasks send nothing.
	h.ok("list_tasks", map[string]any{}, "")
	h.ok("send_message", map[string]any{"message": "hello"}, "mcp-1")
	h.fails(400, "cannot be cancelled", "cancel_task", map[string]any{"taskId": c}, "")
	h.exec("UPDATE tasks SET progress = progress")
	all.quiet()
	two.quiet()

	// A foreign key action changes the task when its meeting is deleted.
	h.exec("DELETE FROM meetings WHERE id = ?", m)
	all.expect([]string{a}, nil)

	// The hourly cleanup deletes the cancelled task; the smaller list gets the next one back.
	h.clock.Set(start.AddDate(0, 0, 8))
	if _, err := h.core.Cleanup(t.Context(), "host", true); err != nil {
		t.Fatal(err)
	}
	all.quiet()
	if _, err := h.core.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	all.expect(nil, []string{c})
	two.expect([]string{a}, []string{c})

	two.close()
	d := h.newTask(map[string]any{})
	all.expect([]string{d}, nil)
	two.quiet()
	all.close()
	if h.core.tasks.active.Load() || len(h.core.tasks.links) != 0 || h.core.tasks.timer != nil {
		t.Fatal("still watching without a link")
	}
}

func TestWatchTasksExpiry(t *testing.T) {
	h := newHarness(t)
	h.clock.Reset()
	assigned := h.newTask(map[string]any{"ttl": 400})
	plain := h.newTask(map[string]any{"ttl": 400})
	h.dispatch(assigned)
	v := h.watchTasks(0)
	if v.tasks[assigned]["status"] != "pending" {
		t.Fatalf("snapshot %v", v.tasks)
	}
	// Nothing writes: an assigned task reads as failed at its deadline.
	v.expect([]string{assigned}, nil)
	if got := v.tasks[assigned]; got["status"] != "failed" || got["error_message"] != "TTL expired" {
		t.Fatalf("expired %v", got)
	}
	v.quiet()
	// The other one, and the time of both, change with the cleanup.
	if _, err := h.core.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	v.expect([]string{assigned, plain}, nil)
}

// Links subscribe while tasks are written: nothing is missing between the
// snapshot and the deltas, and the last state arrives.
func TestWatchTasksWhileWriting(t *testing.T) {
	h := newHarness(t)
	var ids []string
	for range 4 {
		ids = append(ids, h.newTask(map[string]any{}))
	}
	var writers sync.WaitGroup
	for _, id := range ids {
		writers.Go(func() {
			for i := range 15 {
				if r := h.call("update_task", map[string]any{"taskId": id, "status": "running", "progress": float64(i+1) / 15}, ""); r.status != 200 {
					t.Errorf("update %d %s", r.status, r.err)
				}
			}
		})
	}
	var views []*taskView
	for range 4 {
		views = append(views, h.watchTasks(0))
	}
	last := map[string]float64{}
	first := views[0]
	for id, task := range first.tasks {
		last[id] = task["progress"].(float64)
	}
	writers.Wait()
	for _, v := range views {
		for !v.same() {
			v.delta()
			if v == first {
				for id, task := range v.tasks {
					if p := task["progress"].(float64); p < last[id] {
						t.Fatalf("%s went back from %v to %v", id, last[id], p)
					} else {
						last[id] = p
					}
				}
			}
		}
		v.quiet()
	}
}

func TestWatchTasksRequest(t *testing.T) {
	h := newHarness(t)
	l, frames := h.openLink()
	defer l.Close()
	ask := func(params string) float64 {
		t.Helper()
		if err := l.Receive([]byte(`{"id":1,"watchTasks":` + params + `}`)); err != nil {
			t.Fatal(err)
		}
		return h.nextFrame(frames)["status"].(float64)
	}
	for _, bad := range []string{`{"limit":0}`, `{"limit":501}`, `{"status":"running"}`, `[]`, `null`} {
		if status := ask(bad); status != 400 {
			t.Fatalf("%s: %v", bad, status)
		}
	}
	if status := ask(`{"limit":500}`); status != 200 {
		t.Fatalf("limit 500: %v", status)
	}
	if status := ask(`{}`); status != 400 {
		t.Fatalf("second watch: %v", status)
	}
}

// A transaction that is rolled back has told of its writes already: nothing is
// sent for them, and the next change is not lost.
func TestWatchTasksRolledBack(t *testing.T) {
	h := newHarness(t)
	id := h.newTask(map[string]any{})
	v := h.watchTasks(0)
	failed := errors.New("no")
	for range 3 {
		err := h.core.d.Store.Tx(t.Context(), func(tx *sql.Tx) error {
			if _, err := tx.Exec("UPDATE tasks SET progress = 0.9"); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM tasks"); err != nil {
				return err
			}
			// The refresh is under way before the end of the transaction.
			time.Sleep(20 * time.Millisecond)
			return failed
		})
		if !errors.Is(err, failed) {
			t.Fatal(err)
		}
	}
	v.quiet()
	h.ok("update_task", map[string]any{"taskId": id, "status": "running", "progress": 0.1}, "")
	v.expect([]string{id}, nil)
}
