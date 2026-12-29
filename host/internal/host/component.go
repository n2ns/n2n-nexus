package host

import (
	"os"
	"path/filepath"
	"strconv"
	"time"

	"nexus/host/internal/taskdispatch"
)

// WatchUpgrade accepts only a request for this exact lock holder. Leave
// assigned and accepted work time to finish; the updater can retry later.
func (h *Host) WatchUpgrade(root string, done <-chan struct{}, restart func()) {
	path := filepath.Join(root, UpdateRestartFile)
	go func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				data, err := os.ReadFile(path)
				if err != nil || string(data) != strconv.Itoa(os.Getpid()) {
					continue
				}
				var busy bool
				err = h.store.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks t JOIN task_dispatches d ON `+taskdispatch.Current+`
       WHERE d.status IN ('assigned','accepted') AND t.status IN ('pending','running')
       AND COALESCE(`+taskdispatch.Deadline+` > ?,1))`, time.Now().UnixMilli()).Scan(&busy)
				if err != nil || busy {
					continue
				}
				if os.Remove(path) == nil {
					restart()
					return
				}
			}
		}
	}()
}
