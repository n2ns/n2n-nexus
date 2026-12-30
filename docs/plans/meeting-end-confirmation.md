# Confirming the end of a meeting

This supplements [Meetings with a user seat](human-seat-meetings.md).

## What went wrong

A user asked an AI to chair a discussion. After the participants agreed on a proposal, the user added a second question, “Who should do the work?” The chair collected everyone’s reasons and closed the meeting. The user was still evaluating the answers and went on to reject two of the reasons.

Two things made early closure possible. If the chair forgot to reserve the user’s seat, AI consensus could close the meeting automatically. Even with the seat reserved, the chair could end the meeting in a single call.

## How it works

When a user asks an AI to chair a meeting, the chair holds the user’s seat by default. AI consensus is reported and the meeting stays open. An explicitly AI-only meeting can still close by consensus.

The first request to end the meeting leaves it open. Nexus gives the chair a private reminder, without showing the user a dialog.

> Did the user participate? If so, did they explicitly agree to end this meeting?
>
> Approving a proposal, hearing from everyone, reaching consensus and remaining silent do not establish consent to end the meeting. Review the conversation before proceeding.

The chair checks what the user said. A missing seat alone does not establish that the meeting was AI-only. If the user already asked to end the meeting, the chair confirms without asking again. Otherwise, the chair continues the discussion or waits. In an AI-only meeting the chair can confirm after checking that no user participated.

Only the same conversation can confirm the request for that meeting. A new meeting message cancels the pending confirmation. The chair reads the new message and reassesses whether the meeting should end.

## Why ask the chair twice?

The reminder comes at the point where the chair might mistake agreement on one item for permission to end the whole meeting. Users can express their intent in their own language without learning a command. Nexus enforces the second step. The chair still has to interpret the user’s words correctly.
