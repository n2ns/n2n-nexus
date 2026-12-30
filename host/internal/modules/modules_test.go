package modules

import (
	"encoding/json"
	"fmt"
	"maps"
	"sync"
	"testing"

	"nexus/host/internal/clock"
	"nexus/host/internal/store"
)

// view keeps the values under a prefix from the answer to its watch and the
// changes, as a program does. Do and Notify are called one after the other.
type view struct {
	watcher Watcher
	mu      sync.Mutex
	started bool
	early   int
	values  map[string]string
}

func (v *view) watch(t *testing.T, d *Data, prefix string) {
	v.values = map[string]string{}
	v.watcher.Notify = func(c Change) {
		v.mu.Lock()
		defer v.mu.Unlock()
		if !v.started {
			v.early++
		}
		if c.Deleted {
			delete(v.values, c.Key)
		} else {
			v.values[c.Key] = string(c.Value)
		}
	}
	do(t, d, &v.watcher, Request{Module: "m", Op: "watch", Key: prefix}, func(body map[string]any) {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.started = true
		for _, item := range body["items"].([]Item) {
			v.values[item.Key] = string(item.Value)
		}
	})
}

func do(t *testing.T, d *Data, w *Watcher, r Request, answer func(map[string]any)) {
	raw, _ := json.Marshal(r)
	d.Do(t.Context(), w, raw, func(status int, body map[string]any) {
		if status != 200 {
			t.Errorf("%s: %d %v", raw, status, body)
		} else if answer != nil {
			answer(body)
		}
	})
}

// Links begin to watch while others write: no change is missing between the
// values of the answer and the changes after it, and none comes before it.
func TestWatchWhileWriting(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := New(st, clock.System{})
	var writers sync.WaitGroup
	for n := range 4 {
		writers.Go(func() {
			w := &Watcher{}
			for i := range 100 {
				r := Request{Module: "m", Op: "put", Key: fmt.Sprintf("%d/%d", i%2, i%7), Value: json.RawMessage(fmt.Sprint(n*1000 + i))}
				if i%5 == 4 {
					r.Op, r.Value = "delete", nil
				}
				do(t, d, w, r, nil)
			}
		})
	}
	views := make([]view, 20)
	var watching sync.WaitGroup
	for i := range views {
		watching.Go(func() { views[i].watch(t, d, []string{"", "1/"}[i%2]) })
	}
	watching.Wait()
	d.Leave(&views[0].watcher)
	left := maps.Clone(views[0].values)
	writers.Wait()
	for i := range views[1:] {
		v := &views[i+1]
		want := map[string]string{}
		do(t, d, &Watcher{}, Request{Module: "m", Op: "list", Key: []string{"", "1/"}[(i+1)%2]}, func(body map[string]any) {
			for _, item := range body["items"].([]Item) {
				want[item.Key] = string(item.Value)
			}
		})
		if v.early != 0 || !maps.Equal(v.values, want) {
			t.Fatalf("view %d has %v (%d changes before its answer), want %v", i+1, v.values, v.early, want)
		}
	}
	if !maps.Equal(left, views[0].values) {
		t.Fatal("a link that left was told a change")
	}
}
