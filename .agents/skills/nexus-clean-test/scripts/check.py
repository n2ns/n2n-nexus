#!/usr/bin/env python3
"""Verify one fresh checksum exchange without printing messages or transcripts."""
import json
import re
import sqlite3
import subprocess
import sys
from pathlib import Path


def assistant_said(line, expected):
    row = json.loads(line)
    if row.get("type") == "response_item":
        msg = row["payload"]
    elif row.get("type") == "assistant":
        msg = row["message"]
    else:
        return False
    return msg.get("role") == "assistant" and any(
        isinstance(part, dict) and part.get("type") in ("text", "output_text")
        and expected in part.get("text", "")
        for part in msg.get("content", [])
    )


def tool_returned(line, expected):
    row = json.loads(line)
    if row.get("type") == "response_item":
        item = row["payload"]
        return item.get("type") in ("custom_tool_call_output", "function_call_output") and (
            expected in str(item.get("output", ""))
        )
    if row.get("type") != "user":
        return False
    return any(
        isinstance(part, dict) and part.get("type") == "tool_result"
        and expected in str(part.get("content", ""))
        for part in row["message"].get("content", [])
    )


def observed(directory, client, sid, predicate, output):
    base = {"claude": ".claude/projects", "codex": ".codex/sessions"}[client]
    suffix = sid.split(":")[-1]
    for path in (directory / "home" / base).rglob(f"*{suffix}.jsonl"):
        with path.open() as stream:
            if any(predicate(line, output) for line in stream):
                return True
    return False


def main(root, sender, receiver, filename, value):
    root = Path(root).resolve()
    if root.parent != Path("/var/tmp") or not root.name.startswith("nexus-lab."):
        sys.exit("Expected a clean test directory")
    if not all(re.fullmatch("[a-z][a-z0-9_-]*", x) for x in (sender, receiver)):
        sys.exit("Invalid session name")
    if not re.fullmatch(r"[a-z][a-z0-9_-]*\.txt", filename):
        sys.exit("Invalid test filename")
    source = root / sender
    work = root / receiver / "work"
    target = work / filename
    if target.is_symlink() or not target.is_file() or target.read_bytes() != (value + "\n").encode():
        sys.exit("Missing or incorrect file")
    output = subprocess.check_output(["cksum", filename], cwd=work, text=True).strip()
    db = sqlite3.connect((root / "data/nexus.db").as_uri() + "?mode=ro", uri=True)
    rows = db.execute("""
        SELECT a.client, a.id, b.client, b.id, m.status, r.status, m.created_at, r.read_at
        FROM agent_messages m
        JOIN agent_messages r ON r.reply_to=m.id AND r.from_id=m.to_id AND r.to_id=m.from_id
        JOIN agent_sessions a ON m.from_id=a.id
        JOIN agent_sessions b ON m.to_id=b.id
        WHERE instr(a.cwd || '/', ? || '/')=1 AND instr(b.cwd || '/', ? || '/')=1
          AND instr(m.text,?) AND instr(r.text,?)
    """, (str(source / "work"), str(work), filename, output)).fetchall()
    if len(rows) != 1:
        sys.exit(f"Expected one matching request/reply pair, found {len(rows)}")
    client, sid, peer, peer_id, sent, reply, start, end = rows[0]
    if (sent, reply) != ("read", "read"):
        sys.exit("Request or reply was not read")
    if not observed(root / receiver, peer, peer_id, tool_returned, output):
        sys.exit("No matching tool output in the receiver's transcript")
    if not observed(source, client, sid, assistant_said, output):
        sys.exit("No exact checksum line in the sender's assistant text. Check the UI for reformatting.")
    print(sender, receiver, start, end, output, "read, read, tool output, assistant text")


if __name__ == "__main__":
    if len(sys.argv) != 6:
        sys.exit("check.py ROOT SENDER RECEIVER FILENAME VALUE")
    main(*sys.argv[1:])
