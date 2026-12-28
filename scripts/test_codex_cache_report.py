"""运行 python -B -m unittest discover -s scripts -p test_codex_cache_report.py"""

import json
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path
from uuid import UUID

from codex_cache_report import report


START = datetime(2020, 1, 1, tzinfo=timezone.utc)


def event(kind, seconds=0, **payload):
    return dict(type=kind, timestamp=(START + timedelta(seconds=seconds)).isoformat(), payload=payload)


def usage(seconds, n=100, cached=0):
    return event("token_usage_record", seconds, response_id=str(seconds),
                 usage=dict(input_tokens=n, cached_input_tokens=cached))


def message(role, text):
    return event("response_item", type="message", role=role, content=[dict(text=text)])


TURN = event("event_msg", type="task_started")
USER = message("user", "private-message")
HEADER = message("developer", "<pro-memory-context>pro-memory status: synced")
RECALL = message("developer", "<pro-memory-context>private-card")
NOTIFY = event("event_msg", type="token_count")


class ReportTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def write(self, i, events, **options):
        meta = dict(originator="Codex Desktop", model_provider="openai",
                    source="vscode", id=str(UUID(int=i)))
        meta.update(options)
        with (self.root / f"rollout-{i}.jsonl").open("w", encoding="utf-8") as f:
            for record in [event("session_meta", **meta), *events]:
                print(json.dumps(record), file=f)

    def run_report(self):
        return report(self.root, START, START + timedelta(days=1))

    def test_dedup_and_exclusive_groups(self):
        self.write(1, [TURN, HEADER, USER, RECALL, usage(1), NOTIFY, usage(1),
                       usage(2, 200, 100), USER, usage(3, 250, 200),
                       TURN, USER, RECALL, usage(4, 300, 250), TURN, USER,
                       usage(5, 400, 300), event("compacted"), HEADER, usage(6)])
        result = self.run_report()
        self.assertEqual(result["sessions_with_opening"], 1)
        self.assertEqual(result["sessions_with_recall"], 1)
        self.assertEqual(result["overall"]["requests"], 6)
        self.assertEqual(result["overall"]["cached_percent"], round(85000 / 1350, 3))
        self.assertEqual(result["duplicates"], 1)
        self.assertTrue(all(x["requests"] == 1 for x in result["groups"].values()))
        self.assertTrue(all(x["requests"] == 1 for x in result["short_followups"].values()))
        self.assertNotIn("private-", json.dumps(result))

    def test_window_and_opening(self):
        self.write(2, [TURN, USER, usage(-1), event("compacted"), HEADER, usage(1),
                       TURN, USER, usage(600), TURN, USER, usage(610, 90)])
        self.write(3, [TURN, HEADER, USER, RECALL, usage(-1), TURN, USER, usage(1)])
        result = self.run_report()
        self.assertEqual(result["missing_opening_ids"], [str(UUID(int=2))])
        self.assertEqual(result["sessions_with_recall"], 0)
        self.assertEqual(result["groups"]["first_request"]["requests"], 0)
        self.assertEqual(result["groups"]["followup_without_recall"]["requests"], 3)
        self.assertEqual(result["short_followups"]["followup_without_recall"]["requests"], 1)

    def test_scope_and_legacy(self):
        self.write(1, [usage(1)], source={"subagent": "test"})
        self.write(2, [usage(1)], model_provider="custom")
        self.write(3, [usage(1)], originator="codex-acp")
        self.write(4, [usage(1)], forked_from_id="fork")
        self.write(5, [NOTIFY])
        self.write(6, [usage(1, 2, 3), usage(2)])
        result = self.run_report()
        self.assertEqual(result["sessions"], 1)
        self.assertEqual(result["overall"]["requests"], 1)
        self.assertEqual(result["invalid_records"], 1)
        self.assertEqual(result["notification_only_sessions"], 1)


if __name__ == "__main__":
    unittest.main()
