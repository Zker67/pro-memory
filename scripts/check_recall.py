"""Offline recall acceptance using the actual CLI. See docs/operations.md."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing, nullcontext
import hashlib
import json
import math
import os
from pathlib import Path
import sqlite3
import statistics
import subprocess
import tempfile
import threading
import time
import uuid


DAILY = (1, 2, 4)
STRESS = (8, 16)
BUDGET_MS = 150
PROMPT = "How do we package Go releases?"
ROOT = Path(__file__).resolve().parents[1]


def arguments(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--exe", type=Path, required=True, help="Trusted pro-memory executable")
    parser.add_argument("--state-db", type=Path, help="Use a read-only SQLite backup as the fixture")
    parser.add_argument("--rounds", type=int, choices=range(1, 11))
    parser.add_argument("--stress", type=int, choices=STRESS,
                        help="Run only this diagnostic load, separate from daily acceptance")
    parser.add_argument("--hold-writer", action="store_true",
                        help="Hold a write lock on the temporary copy during stress delivery")
    args = parser.parse_args(argv)
    if args.hold_writer and not args.stress:
        parser.error("--hold-writer requires an explicit --stress level")
    args.workers = (args.stress,) if args.stress else DAILY
    if args.rounds is None:
        args.rounds = 1 if args.stress else 5
    return args


def environment(home):
    env = {k: os.environ[k] for k in ("SYSTEMROOT", "WINDIR", "SYSTEMDRIVE") if k in os.environ}
    for key in ("PRO_MEMORY_HOME", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
                "XDG_CONFIG_HOME", "XDG_DATA_HOME", "TEMP", "TMP", "TMPDIR"):
        env[key] = str(home)
    env.update(PRO_MEMORY_HOOK_TRACE="1", PATH=str(home / "empty-bin"), GIT_CONFIG_NOSYSTEM="1")
    return env


def readonly(path):
    return closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True))


def counts(db):
    return db.execute("""SELECT (SELECT count(*) FROM facts), (SELECT count(*) FROM sync_jobs),
                (SELECT count(*) FROM capture_queue), (SELECT count(*) FROM native_messages)""").fetchone()


def seed(home, source, cli):
    db_path = home / "state.db"
    if source:
        with readonly(source.resolve(strict=True)) as src, closing(sqlite3.connect(db_path)) as target:
            src.execute("PRAGMA query_only=ON")
            src.backup(target, pages=256)
    config = {"collector": {"mode": "off"}, "sync": {"auto_trigger": False},
              "llm": {"provider": "none"}, "recall": {"mode": "local", "cross_project": False},
              "injection": {"enabled": True, "timeout_ms": BUDGET_MS},
              "hosts": {"disabled": []}, "limits": {"project_index_max_lines": 0}}
    (home / "config.json").write_text(json.dumps(config), encoding="utf8")
    marker = "pmfixture_" + uuid.uuid4().hex
    cli("add", "--category", "preference", "--tags", "release,packaging",
        "Go packaging releases require CGO_ENABLED=0. " + marker)
    # The CLI regenerates the sample project's opening notes on add. A
    # fact already in the static header must not count as a dynamic recall.
    notes, = (home / "memory" / "projects").glob("*/notes.md")
    notes.write_text("# Sample project\n", encoding="utf8")
    with readonly(db_path) as db:
        [(fact,)] = db.execute("SELECT id FROM facts WHERE instr(content,?)>0", (marker,))
        return marker, fact, counts(db)


def metrics(rows):
    elapsed = sorted(r["ms"] for r in rows)
    return {"requests": len(rows), "expected": sum(r["expected"] for r in rows),
            "timeouts": sum(r["timeout"] for r in rows), "errors": sum(r["error"] for r in rows),
            "p50_ms": round(statistics.median(elapsed), 2),
            "p95_ms": round(elapsed[math.ceil(0.95 * len(rows)) - 1], 2)}


def wave(cli, project, home, sessions, marker, retry):
    """One independent CLI per session. Read traces only after all processes exit."""
    if not 1 <= len(sessions) <= max(STRESS):
        raise ValueError(f"The recall check supports 1 to {max(STRESS)} simultaneous sessions")
    trace = home / "hook-trace.log"
    offset = trace.stat().st_size if trace.exists() else 0
    barrier = threading.Barrier(len(sessions), timeout=15)

    def deliver(sid):
        payload = json.dumps(dict(session_id=sid, cwd=str(project), prompt=PROMPT,
                                  hook_event_name="UserPromptSubmit")).encode()
        barrier.wait()
        start = time.perf_counter()
        out = cli("hook", "--host", "codex", "--event", "prompt", payload=payload)
        elapsed = (time.perf_counter() - start) * 1000
        result = json.loads(out)
        msg = result.get("hookSpecificOutput", {})
        hit = msg.get("hookEventName") == "UserPromptSubmit" and marker in msg.get("additionalContext", "")
        return sid, {"ms": elapsed, "expected": result == {} if retry else hit}

    with ThreadPoolExecutor(max_workers=len(sessions)) as pool:
        rows = dict(pool.map(deliver, sessions))
    seen = set()
    with trace.open("rb") as f:
        f.seek(offset)
        for line in f:
            item = json.loads(line)
            sid = item["session_id"]
            if sid not in rows or sid in seen:
                raise RuntimeError("Unexpected or duplicate Hook trace")
            seen.add(sid)
            rows[sid].update(timeout=bool(item.get("timed_out")),
                             error=bool(item.get("error")) or item.get("timeout_ms") != BUDGET_MS)
    if seen != set(sessions):
        raise RuntimeError("Missing Hook trace")
    return list(rows.values())


def missing_receipts(home, sessions, fact, allow_pending):
    missing = 0
    with readonly(home / "state.db") as db:
        for sid in sessions:
            row = db.execute("SELECT last_prompt_hash,injected_fact_ids FROM inject_state WHERE session_id=?",
                             (sid,)).fetchone()
            stored = row and row[0] and fact in row[1].split(",")
            path = home / ("prompt-" + hashlib.sha256(sid.encode()).hexdigest()[:32] + ".json")
            if path.exists():
                try:
                    pending = json.loads(path.read_bytes())
                except (OSError, ValueError):
                    # A process interrupted after reservation may leave an
                    # empty file. Count that failure and still report the wave.
                    missing += 1
                    continue
                if not (allow_pending and isinstance(pending, dict) and pending.get("hash")
                        and isinstance(pending.get("ids"), list) and fact in pending["ids"]):
                    missing += 1
            elif not stored:
                missing += 1
    return missing


def passed(case):
    return (not case["receipt_errors"] and
            all(m["requests"] == m["expected"] and not m["timeouts"] and not m["errors"]
                for m in (case["first"], case["repeat"])))


def run(args):
    exe = args.exe.resolve(strict=True)
    tmp = Path(tempfile.gettempdir()).resolve()
    if tmp.is_relative_to(ROOT):
        raise RuntimeError("Choose a temporary directory outside the repository")
    report = {"profile": "stress" if args.stress else "daily", "locked": args.hold_writer,
              "sha256": hashlib.sha256(exe.read_bytes()).hexdigest(), "rounds": args.rounds,
              "fixture": "snapshot" if args.state_db else "synthetic", "cases": []}
    with tempfile.TemporaryDirectory(dir=tmp, prefix="pm-recall-") as d:
        home, project = Path(d) / "home", Path(d) / "sample"
        home.mkdir()
        (project / ".git").mkdir(parents=True)
        env = environment(home)

        def cli(*cmd, payload=b""):
            p = subprocess.run([exe, *cmd], input=payload, cwd=project, env=env,
                               capture_output=True, timeout=20)
            if p.returncode or p.stderr:
                raise RuntimeError("CLI failed during " + cmd[0])
            return p.stdout

        marker, fact, before = seed(home, args.state_db, cli)
        for n in args.workers:
            first, repeat, errors = [], [], 0
            for _ in range(args.rounds):
                sessions = ["fixture-" + uuid.uuid4().hex for _ in range(n)]
                lock = closing(sqlite3.connect(home / "state.db")) if args.hold_writer else nullcontext()
                with lock as writer:
                    if writer:
                        writer.execute("BEGIN IMMEDIATE")
                    first.extend(wave(cli, project, home, sessions, marker, False))
                    errors += missing_receipts(home, sessions, fact, allow_pending=True)
                repeat.extend(wave(cli, project, home, sessions, marker, True))
                errors += missing_receipts(home, sessions, fact, allow_pending=False)
            case = dict(workers=n, first=metrics(first), repeat=metrics(repeat), receipt_errors=errors)
            case["passed"] = passed(case)
            report["cases"].append(case)
        with readonly(home / "state.db") as db:
            report["counts_unchanged"] = before == counts(db)
        report["no_jev_log"] = not (home / "jev-usage.jsonl").exists()
        report["passed"] = (report["counts_unchanged"] and report["no_jev_log"] and
                            all(case["passed"] for case in report["cases"]))
    return report


if __name__ == "__main__":
    report = run(arguments())
    print(json.dumps(report, indent=2))
    raise SystemExit(0 if report["passed"] else 1)
