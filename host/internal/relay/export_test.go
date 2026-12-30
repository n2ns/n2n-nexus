package relay

import "time"

// The tests cannot wait for the real times. A refused host never asks again by
// itself in them.
func init() {
	timing.look, timing.retry, timing.maxRetry, timing.refused = 20*time.Millisecond, 20*time.Millisecond, 100*time.Millisecond, time.Hour
}
