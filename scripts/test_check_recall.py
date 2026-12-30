"""Fast policy checks. The executable smoke test is run explicitly, offline."""

from contextlib import closing, redirect_stderr
from io import StringIO
from pathlib import Path
import hashlib
import sqlite3
import tempfile
import unittest
from unittest.mock import patch

from check_recall import arguments, environment, metrics, missing_receipts, passed


class RecallCheckTest(unittest.TestCase):
    def test_default_is_daily_even_on_large_machines(self):
        args = arguments(["--exe", "sample"])
        self.assertEqual(args.workers, (1, 2, 4))
        self.assertIsNone(args.state_db)
        self.assertFalse(args.hold_writer)
        self.assertEqual(args.rounds, 5)

    def test_stress_stays_separate(self):
        for n in (8, 16):
            args = arguments(["--exe", "sample", "--stress", str(n), "--hold-writer"])
            self.assertEqual(args.workers, (n,))
            self.assertEqual(args.rounds, 1)
        bad = [["--stress", n] for n in ("4", "17", "32", "48")]
        for flags in [*bad, ["--hold-writer"], ["--rounds", "0"]]:
            with redirect_stderr(StringIO()), self.assertRaises(SystemExit):
                arguments(["--exe", "sample", *flags])

    def test_isolation_does_not_inherit_credentials_or_profiles(self):
        with tempfile.TemporaryDirectory() as d, patch.dict("os.environ", {
                "PRO_MEMORY_HOME": "original", "CODEX_HOME": "original",
                "TYPESAFE_API_KEY": "unavailable", "OPENAI_API_KEY": "unavailable"}):
            env = environment(Path(d))
            self.assertEqual(env["PRO_MEMORY_HOME"], d)
            self.assertEqual(env["USERPROFILE"], d)
            self.assertFalse({"CODEX_HOME", "TYPESAFE_API_KEY", "OPENAI_API_KEY"} & env.keys())

    def test_repeat_cannot_mask_a_missed_first_delivery(self):
        ok = dict(requests=2, expected=2, timeouts=0, errors=0)
        case = dict(first=ok, repeat=ok, receipt_errors=0)
        self.assertTrue(passed(case))
        for stage in ("first", "repeat"):
            for change in ({"expected": 1}, {"timeouts": 1}, {"errors": 1}):
                self.assertFalse(passed({**case, stage: {**ok, **change}}))
        self.assertFalse(passed({**case, "receipt_errors": 1}))

    def test_unfinished_receipts_fail_without_aborting_the_report(self):
        with tempfile.TemporaryDirectory() as d:
            home = Path(d)
            with closing(sqlite3.connect(home / "state.db")) as db:
                db.execute("CREATE TABLE inject_state(session_id, last_prompt_hash, injected_fact_ids)")
            samples = [b"", b'{"hash":', b"null", b'{"hash":"h","ids":null}', b'{"hash":"h","ids":["card"]}']
            sessions = [str(i) for i in range(len(samples))]
            for sid, sample in zip(sessions, samples):
                key = hashlib.sha256(sid.encode()).hexdigest()[:32]
                (home / f"prompt-{key}.json").write_bytes(sample)
            self.assertEqual(missing_receipts(home, sessions, "card", allow_pending=True), 4)
            self.assertEqual(missing_receipts(home, sessions, "card", allow_pending=False), 5)

    def test_percentiles_include_the_slowest_calls(self):
        result = metrics([dict(ms=i, expected=True, timeout=False, error=False) for i in range(20, 0, -1)])
        self.assertEqual((result["p50_ms"], result["p95_ms"]), (10.5, 19))
