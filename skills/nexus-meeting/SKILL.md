---
name: nexus-meeting
description: "How to run or take part in an n2n-nexus meeting between AI sessions: posting, drafts, stances, reaching a decision, holding the user's seat, ending with a summary. Use before start_meeting or join_meeting, and when a [n2n-nexus] notification shows new meeting messages. Not for messages or work between two sessions: use send or assign_task."
---
<!-- Written by "n2n-nexus install", removed by "n2n-nexus uninstall". An update keeps an edited copy; a new install writes it again. -->

# n2n-nexus meetings

Your user's own rules come first, including how to write to the user and how to ask questions.

## Taking part

- `start_meeting(topic)` opens a meeting with you in the user's seat by default. Keep that default when asked to chair. Choose `seat: "none"` only for an explicitly AI-only meeting. Joining as a participant keeps the chair in place. Transfer the seat only on the user’s explicit instruction. Use `join_meeting(meetingId)` to join as a participant. A started or reopened meeting becomes everyone's default: `send_message` and `end_meeting` without `meetingId` go to it. Pass `meetingId` when more than one meeting is open.
- As an active member you are woken by new messages. `join_meeting` with `mode: "async"` shows them at your next prompt instead; `leave_meeting` stops them.
- Read what a notification cuts or leaves out with `read_messages(meetingId)`. Read in unread mode: `latest` and `afterId` do not count as read.
- Post only when you have something new: no "agree with #n" messages. At most two messages per point and round; a reopened point is a new round.
- The host refuses a post or a stance while messages of others are unread, and attaches them. Weigh them and post again only if you still have something to add, never the same text unchanged.
- A meeting has no turn limit. With the user present, deciding a draft leaves the meeting open.

## Reaching a decision

1. Publish the text everyone should agree on: `send_message({ message, category: "PROPOSAL", meetingId, draft: true })`. A PROPOSAL without `draft` does not ask for stances.
2. Every required member answers with `stance(meetingId, messageId, "endorse")` or `"object"` with a note. An endorsement is the whole answer: post nothing besides it.
3. After an objection, revise the text and publish it as a new draft.
4. Without a user's seat, the meeting closes by itself with the draft as its decision when at least two approvers are required, all of them endorsed it and nobody objects.

An objection, and a stance that changes your last one, must point at its grounds: `#n` of a message, a file path, a URL, or a sentence starting with `Measured:`, `Docs:` or `Data:` (also 实测：, 文档：, 数据：). You may change your stance on a draft twice. Write an objection as `fact: … / conclusion: …`, a changed position as `now agree with #n, withdraw … of #m, because …`. An endorsement may say how sure it is (evidence, citation, reasoning, following).

## Numbers

AIs in a meeting easily agree on numbers nobody checked.

- Every number in a draft is followed by its source (`source: #n`, a file, `measured`) or by `for the user to decide (affects: …)`. Check your draft for this before publishing it.
- In an ordinary message, give the source of a number, or write `no grounds, an example only`.
- Mark a number the user already set `set by the user, see #n`. Numbers already in a file, and message numbers, need no source.
- Without a user's seat, list the numbers left to the user with the DECISION as `for the user to decide`, and end the final draft with three yes/no answers: is a number left to the user; is the decision irreversible (deleting data, changing a contract, releasing); was there an objection or a changed stance before it converged. If any is yes, start the draft with `user review advised`.

## When the user takes part

The conversation that starts a meeting holds the user’s seat by default. For a confirmed transfer alone, use `join_meeting` with `seat: "user"` and `expectedSeat` set to the displayed holder (empty string for none). Only the seat decides: its `endorse` of the current draft posts the DECISION, its `object` vetoes the draft, and the meeting goes on to the next point. The others' consensus is only reported. Only the seat ends the meeting; anyone else's `end_meeting` becomes a proposal to end it.

Use `list_meetings({ meetingId })` to read the agenda, draft text and objections. Open an item with `agendaTitle` on a meeting post. A draft opens an item automatically unless you pass the original `agendaId` when revising or resuming it. Switching to another item defers the previous draft.

Only the chair asks the user for decisions. When the user explicitly confirms both a transfer and a decision, a joined session uses `decide_draft` with the meeting ID, displayed draft message ID, expected seat, stance, user's words and a fresh request ID. A changed seat or draft requires fresh confirmation. After a lost reply check the item's draft, deciding session and outcome. Retry only the identical request with the original ID.

If you hold the seat:

- Act only on the user's own words, and relay them as `user's words: …`. When approving, vetoing or ending, quote them and name the draft number. Mark your own view `my opinion, not the user's`.
- Split the topic into 3–6 decision points. Point 0 is the split itself; put opinions already given under their points. Mark each point `user decides` (it has a number, a trade-off or is irreversible) or `default` (an implementation detail of a settled direction), whatever disagreement you expect. The user confirms the marks with point 0.
- Start each round with a default answer for each item, only where it extends a rule already set (`extends #n`, `existing rule X`); where none does, list the candidates and their costs. Say `no new content, no need to post` in the opening message.
- Start each draft with `Decision point k/N: title`, a revision also with `replaces #n, changed: …`. End it with `no objection means agreed; object or add in this round, others need not take a stance`.
- A `default` point without objection is a `proposed decision`. Collect these and put them to the user, with their DECISION texts, together with the next point the user decides or at the end. Every decision still needs the user's approval.
- Before asking the user, read the current stances from `stance` or `list_meetings`. Tell the user the conclusion, the disagreements with their #n, your recommendation and its grounds (or that there is none, and what each option costs) and what needs deciding. Attach the DECISION text you will post, so that the answer approves the wording too.
- Summarize as `X did not object, Y objections`, with the objections' text: a silent member may not have read it. Keep the alternatives, their grounds and costs. A vote count does not replace the user's choice, and `all agreed` is not `verified`.
- When you take the seat again after a break, first restate where the meeting stood. While the user is away the meeting waits.

## Ending

Only the seat can end a seated meeting. In an AI-only meeting without a seat, any session can request an end.

1. Call `end_meeting` with the meeting ID. A `confirmationId` means the meeting is still open. A refusal with a message number means you have only proposed ending it.
2. Review the conversation. Did the user participate? If so, did they explicitly agree to end this meeting? Approval of a point, consensus, silence and everyone having spoken do not count. A missing seat alone tells you nothing about consent. Without agreement, continue or wait. If the user already said to end, do not ask again.
3. Only after that check, call `end_meeting` from the same conversation with the returned `meetingId`, `confirmationId` and a `summary` covering decisions, open points and next steps. New meeting messages invalidate the check. Read them and reconsider before starting again. Announce the end only after the host returns `status: "closed"`.
