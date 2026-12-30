package agents

import (
	"encoding/json"
	"fmt"

	"nexus/host/internal/api"
)

// A direct client reads the items of a wake itself, so it gets them as data
// beside the text for a model (contract/hook.json, schemas.wakeOutput). They
// are never cut, whatever the text leaves out.

type wakeMessage struct {
	ID   string `json:"id"`
	From string `json:"from"`
	Name string `json:"name"`
	// Title and Machine are those of the sender now, "" when there is none.
	Title   string `json:"title"`
	Machine string `json:"machine"`
	Text    string `json:"text"`
	// Answers is the message or broadcast of the recipient that this one answers, "" for none.
	Answers      string          `json:"answers"`
	ExpectsReply bool            `json:"expectsReply"`
	Broadcast    bool            `json:"broadcast"`
	Report       *taskReport     `json:"report,omitempty"`
	Assignment   *wakeAssignment `json:"assignment,omitempty"`
}

// taskReport is the report a message brings to the owner of a task, as
// report_task got it; it is stored with the message (agent_messages.report),
// since the dispatch keeps only its latest report.
type taskReport struct {
	TaskID     string `json:"taskId"`
	DispatchID string `json:"dispatchId"`
	Status     string `json:"status"`
	Text       string `json:"text"`
	ResultURI  string `json:"resultUri"`
}

// wakeAssignment is the task a message assigns to its recipient.
type wakeAssignment struct {
	TaskID     string `json:"taskId"`
	DispatchID string `json:"dispatchId"`
	Revision   int64  `json:"revision"`
	Brief      string `json:"brief"`
}

type wakeNotice struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
	api.NoticeData
}

type wakeMeeting struct {
	MeetingID string               `json:"meetingId"`
	Topic     string               `json:"topic"`
	Messages  []wakeMeetingMessage `json:"messages"`
}

type wakeMeetingMessage struct {
	ID       string `json:"id"`
	Number   int64  `json:"number"`
	From     string `json:"from"`
	Name     string `json:"name"`
	Machine  string `json:"machine"`
	Category string `json:"category"`
	Text     string `json:"text"`
}

// addWakeItems puts the items of b into out, the answer to a background wait of a direct client.
func (a *Agents) addWakeItems(out map[string]any, b batch) error {
	// ids: the client stores a wake before it confirms it, and knows by them the items it already has.
	ids := []string{}
	messages := []wakeMessage{}
	for _, m := range b.messages {
		ids = append(ids, m.ID)
		item := wakeMessage{ID: m.ID, From: m.FromID, Name: m.FromName, Title: m.FromTitle, Machine: m.FromMachine, Text: m.Text,
			ExpectsReply: m.ExpectsReply, Broadcast: m.Kind == "broadcast"}
		if m.ReplyTo != nil {
			item.Answers = *m.ReplyTo
		}
		if m.Report != nil {
			if err := json.Unmarshal([]byte(*m.Report), &item.Report); err != nil {
				return fmt.Errorf("report of message %s: %w", m.ID, err)
			}
		}
		if m.Assignment {
			item.Assignment = &wakeAssignment{}
			if err := a.storage.db().QueryRowContext(bg, "SELECT task_id, id, revision, brief FROM task_dispatches WHERE message_id = ?", m.ID).
				Scan(&item.Assignment.TaskID, &item.Assignment.DispatchID, &item.Assignment.Revision, &item.Assignment.Brief); err != nil {
				return err
			}
		}
		messages = append(messages, item)
	}
	noticeIDs := []int64{}
	notices := []wakeNotice{}
	for _, n := range b.notices {
		noticeIDs = append(noticeIDs, n.ID)
		notices = append(notices, wakeNotice{n.ID, n.Text, n.Data})
	}
	meetings := []wakeMeeting{}
	for _, n := range b.news {
		meeting := wakeMeeting{MeetingID: n.meetingID, Topic: n.topic}
		for _, m := range n.messages {
			id := fmt.Sprintf("%s/%d", n.meetingID, m.seq)
			ids = append(ids, id)
			meeting.Messages = append(meeting.Messages, wakeMeetingMessage{id, m.seq, m.from, m.name, m.machine, m.category, m.text})
		}
		meetings = append(meetings, meeting)
	}
	out["messageIds"], out["noticeIds"] = ids, noticeIDs
	out["messages"], out["notices"], out["meetings"] = messages, notices, meetings
	return nil
}
