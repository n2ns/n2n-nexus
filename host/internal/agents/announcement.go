package agents

import (
	"fmt"
	"slices"
	"strings"

	"nexus/host/internal/protocol"
	"nexus/host/internal/store"
)

type announcement struct {
	text string
	// whole: the messages that text shows whole; wholeMeetings: per meeting up to which one it does.
	whole         []string
	wholeMeetings map[string]int64
	readMessages  []string
	readMeetings  map[string]int64
}

func (b batch) wantsReply() bool {
	wantsReply := func(m *message) bool { return m.ExpectsReply }
	return slices.ContainsFunc(b.messages, wantsReply) || slices.ContainsFunc(b.earlier, wantsReply)
}

func renderAnnouncement(h *protocol.Hook, b batch, client, label, closing string, mark readMark, wantsReply bool) announcement {
	limit := h.Limits.NotifyListLimit
	var lines []string
	var whole []string // messages shown whole
	var shown []string // those marked read
	rest := false      // a message is cut or not listed
	if n := len(b.messages); n > 0 {
		plural := "s"
		if n == 1 {
			plural = ""
		}
		lines = append(lines, fmt.Sprintf("%s %d %s direct message%s:", h.Texts.NoticePrefix, n, label, plural))
		budget := h.Limits.NotifyTextChars
		for i, m := range b.messages {
			if i == limit {
				break
			}
			from := displayName(m.FromName, m.FromMachine, m.FromTitle)
			if m.Kind == "broadcast" {
				to := h.Texts.BroadcastToAll
				if m.Scope != nil {
					to = fmt.Sprintf(h.Texts.BroadcastToProject, *m.Scope)
				}
				lines = append(lines, fmt.Sprintf(h.Texts.BroadcastHeader, m.ID, from, m.FromID, store.Local(m.CreatedAt), to))
			} else {
				lines = append(lines, fmt.Sprintf(h.Texts.MessageHeader, m.ID, from, m.FromID, store.Local(m.CreatedAt)))
			}
			switch {
			case m.ReplyKind != nil && *m.ReplyKind == "broadcast":
				lines = append(lines, fmt.Sprintf(h.Texts.MessageReplyToBroadcast, *m.ReplyTo))
			case m.ReplyTo != nil:
				lines = append(lines, fmt.Sprintf(h.Texts.MessageReplyTo, *m.ReplyTo))
			}
			text, cut := protocol.CutBudget(m.Text, &budget)
			lines = append(lines, text)
			if cut {
				rest = true
				lines = append(lines, fmt.Sprintf(h.Texts.MessageCut, protocol.UnitLen(text), protocol.UnitLen(m.Text)))
			} else {
				whole = append(whole, m.ID)
			}
			if !cut && (mark == markShown || (mark == markNoReply && !m.ExpectsReply) || (mark == markToolNoReply && !m.ExpectsReply && m.Kind == "direct")) {
				shown = append(shown, m.ID)
			}
			lines = append(lines, fmt.Sprintf(h.Texts.MessageEnd, m.ID))
			switch {
			case m.ReplyInWindow:
				lines = append(lines, h.Texts.WindowReplyInstruction)
			case m.ExpectsReply:
				lines = append(lines, fmt.Sprintf(h.Texts.ReplyInstruction, m.ID))
			case m.Assignment:
				lines = append(lines, h.Texts.TaskAssignmentNote)
			default:
				lines = append(lines, h.Texts.NoReplyMark)
			}
		}
		if n > limit {
			rest = true
			lines = append(lines, fmt.Sprintf("- ...and %d more", n-limit))
		}
	}
	if len(b.earlier) > 0 {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.EarlierUnread, len(b.earlier)))
	}
	if len(b.notices) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "Notices:")
		} else {
			lines = append(lines, h.Texts.NoticePrefix+" Notices:")
		}
		for _, n := range b.notices {
			lines = append(lines, "- "+n.Text)
		}
	}
	if len(b.messages) > 0 || len(b.earlier) > 0 {
		if wantsReply {
			lines = append(lines, h.Texts.MessageTrustNote+" "+closing)
			// Claude Code names an MCP tool mcp__<server>__<tool>; the full name saves the model a lookup.
			if client == "claude" {
				lines = append(lines, fmt.Sprintf(h.Texts.ReplyTool, "mcp__"+h.MCPServerName+"__reply"))
			}
		} else if assignment := func(m *message) bool { return m.Assignment || m.ReplyInWindow }; !slices.ContainsFunc(b.messages, assignment) && !slices.ContainsFunc(b.earlier, assignment) {
			// A task assignment is reported, not left unanswered: its own note says how.
			lines = append(lines, h.Texts.MessageInfoNote)
		}
		if rest {
			lines = append(lines, h.Texts.ReadRest)
		}
	}
	for _, n := range b.earlierNews {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.MeetingEarlierUnread, n.topic, n.meetingID, n.count))
	}
	var read, wholeMeetings map[string]int64
	if len(b.news) > 0 {
		news, cut, whole := newsLines(h, b.news)
		wholeMeetings = whole
		lines = append(lines, news...)
		if cut {
			lines = append(lines, h.Texts.MeetingReadRest)
		}
		lines = append(lines, h.Texts.MeetingClosing)
		if mark != markNone && mark != markToolNoReply {
			read = whole
		}
	}
	return announcement{strings.Join(lines, "\n"), whole, wholeMeetings, shown, read}
}

// newsLines shows the news of the meetings, every text whole until the texts
// together reach the contract's notifyTextChars; the message that reaches it
// is cut and the later ones are only counted. It returns the lines, whether
// something was cut or left out, and per meeting the table id of the last
// message shown whole with every one before it shown whole too (0: none).
func newsLines(h *protocol.Hook, news []meetingNews) ([]string, bool, map[string]int64) {
	budget := h.Limits.NotifyTextChars
	var lines []string
	rest := false
	whole := map[string]int64{}
	for _, n := range news {
		first, last := n.messages[0].seq, n.messages[len(n.messages)-1].seq
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.MeetingNews, n.topic, n.meetingID, len(n.messages), first, last))
		cut := false
		for i, m := range n.messages {
			if cut || budget <= 0 {
				rest = true
				lines = append(lines, fmt.Sprintf(h.Texts.MeetingNotShown, len(n.messages)-i, m.seq, last))
				break
			}
			category := ""
			if m.category != "" {
				category = " (" + m.category + ")"
			}
			lines = append(lines, fmt.Sprintf(h.Texts.MeetingMessageHeader, m.seq, displayName(m.name, m.machine, ""), store.Local(m.at), category))
			text, textCut := protocol.CutBudget(m.text, &budget)
			lines = append(lines, text)
			if textCut {
				cut, rest = true, true
				lines = append(lines, fmt.Sprintf(h.Texts.MessageCut, protocol.UnitLen(text), protocol.UnitLen(m.text)))
			} else {
				whole[n.meetingID] = m.row
			}
			lines = append(lines, fmt.Sprintf(h.Texts.MeetingMessageEnd, m.seq))
		}
	}
	return lines, rest, whole
}

// briefNews says in one line what a batch has, without the texts; notices are
// counted only with countNotices. "" when there is nothing new.
func briefNews(h *protocol.Hook, b batch, countNotices bool) string {
	var parts []string
	if n := len(b.messages); n > 0 {
		var from []string
		for _, m := range b.messages {
			if !slices.Contains(from, m.FromName) {
				from = append(from, m.FromName)
			}
		}
		if rest := len(from) - h.Limits.NotifyListLimit; rest > 0 {
			from = append(from[:h.Limits.NotifyListLimit], fmt.Sprintf("%d more", rest))
		}
		parts = append(parts, fmt.Sprintf(h.Texts.BriefMessages, n, strings.Join(from, ", ")))
	}
	for _, n := range b.news {
		parts = append(parts, fmt.Sprintf(h.Texts.BriefMeeting, len(n.messages), oneLine(n.topic), n.meetingID))
	}
	if n := len(b.notices); n > 0 && countNotices {
		parts = append(parts, fmt.Sprintf(h.Texts.BriefNotices, n))
	}
	return strings.Join(parts, "; ")
}

func renderBriefAnnouncement(h *protocol.Hook, b batch) string {
	var lines []string
	if news := briefNews(h, b, false); news != "" {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.BriefHold, news))
	}
	if len(b.earlier) > 0 {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.EarlierUnread, len(b.earlier)))
	}
	for _, n := range b.earlierNews {
		lines = append(lines, h.Texts.NoticePrefix+" "+fmt.Sprintf(h.Texts.MeetingEarlierUnread, n.topic, n.meetingID, n.count))
	}
	if len(b.notices) > 0 {
		lines = append(lines, h.Texts.NoticePrefix+" Notices:")
		for _, n := range b.notices {
			lines = append(lines, "- "+n.Text)
		}
	}
	return strings.Join(lines, "\n")
}
