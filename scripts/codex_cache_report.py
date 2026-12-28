"""只读统计 Codex Desktop 主会话，Python 3.10+，仅输出计数和缺失开场的会话 ID。

用法：python -B scripts/codex_cache_report.py --days 7
只计算 token_usage_record，避免将同一请求的 token_count 通知重复记账。
缓存比例按输入 token 加权。short_followups 是 5 分钟内输入未缩短的追问子集。
"""

import argparse
import json
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
from uuid import UUID


def bucket():
    return dict(requests=0, zero_cache=0, input_tokens=0, cached_input_tokens=0)


def add(stats, n, cached):
    stats["requests"] += 1
    stats["zero_cache"] += cached == 0
    stats["input_tokens"] += n
    stats["cached_input_tokens"] += cached


def summarize(stats):
    n = stats["input_tokens"]
    stats["cached_percent"] = round(100 * stats["cached_input_tokens"] / n, 3) if n else None


def scan(stream, sid, result, since, until):
    seen = set()
    previous = None
    opening = dynamic = compacted = user = active = recalled = False
    has_notifications = False
    turn_start = True
    for line in stream:
        # 避免反序列化工具返回值、附件及其他大块上下文。
        prefix = line[:256]
        if not any(marker in prefix for marker in (
            b'"token_usage_record"', b'"task_started"', b'"token_count"',
            b'"compacted"', b'"developer"', b'"user"',
        )):
            continue
        try:
            entry = json.loads(line)
            kind, p = entry["type"], entry["payload"]
            if kind == "event_msg":
                if p.get("type") == "task_started":
                    user = dynamic = False
                    turn_start = True
                elif p.get("type") == "token_count":
                    has_notifications = True
            elif kind == "compacted":
                compacted = True
            elif kind == "response_item" and p.get("type") == "message":
                if p["role"] == "user":
                    user = True
                elif p["role"] == "developer":
                    for part in p["content"]:
                        text = part.get("text", "").lstrip()
                        if text.startswith("<pro-memory-context>"):
                            if "pro-memory sync digest:" in text or "pro-memory status:" in text:
                                # 压缩后补发的静态头不能计入开场覆盖。
                                if previous is None and not compacted:
                                    opening = True
                            elif user:
                                dynamic = True
            elif kind == "token_usage_record":
                stamp = datetime.fromisoformat(entry["timestamp"].replace("Z", "+00:00"))
                key = p.get("response_id") or (p["turn_id"], p["thread_token_usage"]["total_tokens"])
                usage = p["usage"]
                n, cached = usage["input_tokens"], usage["cached_input_tokens"]
                if not (isinstance(n, int) and isinstance(cached, int) and n > 0 and 0 <= cached <= n):
                    raise ValueError
                if key in seen:
                    result["duplicates"] += 1
                    continue
                seen.add(key)
                if since <= stamp <= until:
                    active = True
                    recalled |= dynamic
                    if compacted:
                        category = "after_compaction"
                    elif previous is None:
                        category = "first_request"
                    elif user and turn_start:
                        category = "followup_with_recall" if dynamic else "followup_without_recall"
                        last_stamp, last_n = previous
                        if 0 < (stamp - last_stamp).total_seconds() <= 300 and n >= last_n:
                            add(result["short_followups"][category], n, cached)
                    elif user:
                        category = "mid_turn_message"
                    else:
                        category = "continuation"
                    add(result["groups"][category], n, cached)
                    add(result["overall"], n, cached)
                # 窗口之前的调用也决定首轮、追问、压缩分类。
                previous = stamp, n
                user = dynamic = compacted = turn_start = False
        except (AttributeError, KeyError, TypeError, ValueError):
            result["invalid_records"] += 1
    if active:
        result["sessions"] += 1
        result["sessions_with_opening"] += opening
        result["sessions_with_recall"] += recalled
        if not opening:
            result["missing_opening_ids"].append(sid)
    elif has_notifications and previous is None:
        result["notification_only_sessions"] += 1


def report(root, since, until):
    followups = ["followup_with_recall", "followup_without_recall"]
    categories = ["first_request", *followups, "mid_turn_message", "continuation", "after_compaction"]
    result = dict(
        since=since.isoformat(), until=until.isoformat(), sessions=0,
        sessions_with_opening=0, sessions_with_recall=0, missing_opening_ids=[],
        duplicates=0, invalid_records=0, unreadable_files=0, notification_only_sessions=0,
        overall=bucket(), groups={k: bucket() for k in categories},
        short_followups={k: bucket() for k in followups},
    )
    sessions = set()
    for path in sorted(root.rglob("rollout-*.jsonl")):
        try:
            if path.stat().st_mtime < since.timestamp():
                continue
            with path.open("rb") as stream:
                meta = json.loads(stream.readline())
                p = meta["payload"]
                if (meta["type"] != "session_meta" or p.get("originator") != "Codex Desktop"
                        or p.get("source") != "vscode" or p.get("model_provider") != "openai"
                        or p.get("forked_from_id")):
                    continue
                sid = str(UUID(p["id"]))
                if sid not in sessions:
                    sessions.add(sid)
                    scan(stream, sid, result, since, until)
        except (OSError, AttributeError, TypeError, ValueError, KeyError):
            result["unreadable_files"] += 1
    for stats in [result["overall"], *result["groups"].values(), *result["short_followups"].values()]:
        summarize(stats)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
    parser.add_argument("--sessions", type=Path, default=home / "sessions")
    parser.add_argument("--days", type=int, default=7)
    args = parser.parse_args()
    if not args.sessions.is_dir() or not 1 <= args.days <= 3650:
        parser.error("会话目录不存在，或天数不在 1 到 3650 之间")
    now = datetime.now(timezone.utc)
    print(json.dumps(report(args.sessions, now - timedelta(days=args.days), now), indent=2))


if __name__ == "__main__":
    main()
