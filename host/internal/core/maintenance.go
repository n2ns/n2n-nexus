package core

import (
	"database/sql"
	"fmt"

	"nexus/host/internal/api"
)

// ---------------------------------------------------------------------------
// host_maintenance

type maintenanceArgs struct {
	Action    string `json:"action"`
	Count     int64  `json:"count"`
	DryRun    bool   `json:"dryRun"`
	MeetingID string `json:"meetingId"`
}

func (c *Core) hostMaintenance(call api.Call, a maintenanceArgs) (any, error) {
	switch a.Action {
	case "cleanup":
		return c.cleanupNow(call, a.DryRun)
	case "export":
		return c.exportMarkdown(call, a.MeetingID)
	default: // prune, clear
		return c.pruneGlobalChat(call, a)
	}
}

// cleanupNow runs the hourly cleanup at once.
func (c *Core) cleanupNow(call api.Call, dryRun bool) (any, error) {
	r, err := c.Cleanup(call.Ctx, call.Actor(), dryRun)
	if err != nil {
		return nil, err
	}
	verb := "Removed or changed"
	if dryRun {
		verb = "Dry run, nothing changed; would remove or change"
	}
	return map[string]any{"ok": true, "message": verb + ": " + r.Counts.String() + ".", "cleanup": r}, nil
}

// exportMarkdown returns a meeting as markdown.
func (c *Core) exportMarkdown(call api.Call, meetingID string) (any, error) {
	if meetingID == "" {
		return nil, api.Errorf("host_maintenance export needs meetingId.")
	}
	var md string
	err := c.tx(call, func(tx *sql.Tx) (err error) {
		md, err = exportMeeting(tx, meetingID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "message": fmt.Sprintf("Meeting %s as markdown.", meetingID), "markdown": md}, nil
}

// pruneGlobalChat removes the oldest a.Count global messages (prune) or all of them (clear).
func (c *Core) pruneGlobalChat(call api.Call, a maintenanceArgs) (any, error) {
	if a.Action == "prune" && a.Count < 1 {
		return nil, api.Errorf("host_maintenance prune needs count ≥ 1 (the number of oldest global messages to remove); use action \"clear\" to remove all.")
	}
	var removed, remaining int64
	err := c.tx(call, func(tx *sql.Tx) error {
		var err error
		switch {
		case a.Action == "clear":
			removed, err = exec(tx, `DELETE FROM global_messages`)
		case a.Count > 0:
			removed, err = exec(tx, `DELETE FROM global_messages WHERE id IN (SELECT id FROM global_messages ORDER BY id LIMIT ?)`, a.Count)
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM global_messages`).Scan(&remaining); err != nil {
			return err
		}
		return c.recordEvent(tx, call.Actor(), "maintenance."+a.Action, "", map[string]any{"removed": removed})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "removed": removed, "remaining": remaining,
		"message": fmt.Sprintf("Removed %d global messages.", removed)}, nil
}
