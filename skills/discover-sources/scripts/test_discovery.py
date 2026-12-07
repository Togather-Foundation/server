import json
import os
import tempfile
import unittest
from datetime import date
from pathlib import Path
from unittest.mock import patch

from discovery import classify, feed_key, inventory, node_inventory, read_state, recipe, record_batch, repair_queue, validate


class DiscoveryTest(unittest.TestCase):
    def test_feed_identity_preserves_paths_and_fetch_url(self):
        self.assertEqual(feed_key("https://example.org/events/?a=2#b"), "https://example.org/events")
        self.assertNotEqual(feed_key("https://example.org/a"), feed_key("https://example.org/b"))
        self.assertNotEqual(feed_key("http://example.org/a"), feed_key("https://example.org/a"))
        with self.assertRaises(ValueError):
            feed_key("https://alice:secret@example.org/")

    def test_resume_and_record_outcomes_for_the_same_feed(self):
        with tempfile.TemporaryDirectory() as directory:
            ledger = Path(directory) / "node.json"
            url = "https://example.org/events/?ical=1"
            record_batch(ledger, {
                "searched": ["west library calendar"],
                "candidates": [{"url": url, "evidence": ["library directory"], "status": "validated"}],
            })
            record_batch(ledger, {
                "searched": ["west library calendar", "city arts directory"],
                "candidates": [{"url": "https://example.org/events", "evidence": ["city arts directory"]}],
            })
            state = read_state(ledger)
            self.assertEqual(state["searched"], ["west library calendar", "city arts directory"])
            self.assertEqual(list(state["candidates"]), [feed_key(url)])
            candidate = state["candidates"][feed_key(url)]
            self.assertEqual(candidate["url"], url)
            self.assertEqual(candidate["status"], "validated")
            self.assertEqual(candidate["evidence"], ["library directory", "city arts directory"])

    def test_invalid_batch_does_not_change_the_checkpoint(self):
        with tempfile.TemporaryDirectory() as directory:
            ledger = Path(directory) / "node.json"
            record_batch(ledger, {"searched": ["initial search"]})
            saved = ledger.read_bytes()
            with self.assertRaises(ValueError):
                record_batch(ledger, {"searched": ["new search"], "candidates": [{"url": "file:///tmp/test"}]})
            self.assertEqual(ledger.read_bytes(), saved)

    def test_rejects_misspelled_or_malformed_batch_collections(self):
        with tempfile.TemporaryDirectory() as directory:
            ledger = Path(directory) / "node.json"
            with self.assertRaisesRegex(ValueError, "unknown batch keys: candidats"):
                record_batch(ledger, {"candidats": []})
            with self.assertRaisesRegex(ValueError, "expected a list for repairs"):
                record_batch(ledger, {"repairs": {}})
            self.assertFalse(ledger.exists())

    def test_unverified_listing_can_be_updated_to_resolved_feed(self):
        with tempfile.TemporaryDirectory() as directory:
            ledger = Path(directory) / "node.json"
            listing = "https://example.org/calendar/"
            resolved = listing + "?ical=1"
            record_batch(ledger, {"candidates": [{"url": listing}]})
            record_batch(ledger, {"candidates": [{"url": resolved, "evidence": [listing]}]})
            self.assertEqual(read_state(ledger)["candidates"][feed_key(listing)]["url"], resolved)

    def test_matches_disabled_and_sitemap_inventory_but_keeps_sibling_feeds(self):
        with tempfile.TemporaryDirectory() as directory:
            configs = Path(directory)
            (configs / "first.yaml").write_text(
                'name: first\nenabled: false\nurl: https://example.org/disabled/\n', encoding="utf-8"
            )
            (configs / "second.yaml").write_text(
                'name: second\nenabled: true\nsitemap:\n  url: https://example.org/sitemap.xml\n', encoding="utf-8"
            )
            known = inventory([configs])
            today = date(2026, 12, 6)
            self.assertEqual(classify({"url": "https://example.org/disabled?a=2"}, known, today), "repair")
            self.assertEqual(classify({"url": "https://example.org/sitemap.xml/"}, known, today), "configured")
            self.assertEqual(classify({"url": "https://example.org/unseen"}, known, today), "candidate")
            candidate = {"url": "https://example.org/unseen", "status": "seasonal", "revisit": "2027-01-01"}
            self.assertEqual(classify(candidate, known, today), "seasonal")
            self.assertEqual(classify(candidate, known, date(2027, 1, 1)), "revisit_due")

    def test_node_inventory_flags_latest_failures_and_leaves_disabled_sources_alone(self):
        rows = [
            ("z-broken", True, "failed", 0),
            ("partially-ingested", True, "completed", 2),
            ("severe-rejections", True, "completed", 100),
            ("a-partial", True, "partial", 0),
            ("disabled", False, "failed", 0),
            ("working", True, "completed", 0),
            ("running", True, "running", 0),
        ]
        with tempfile.TemporaryDirectory() as directory:
            snapshot = Path(directory) / "sources.json"
            snapshot.write_text(json.dumps({"items": [
                {"name": name, "url": f"https://example.org/{name}", "enabled": enabled,
                 "last_run_status": status, "last_run_events_failed": failed,
                 "last_run_error_message": "403 Forbidden" if status == "failed" else None,
                 "last_run_started_at": "2026-12-07T10:00:00Z"}
                for name, enabled, status, failed in rows
            ]}), encoding="utf-8")
            known, repairs = node_inventory(snapshot)
            self.assertEqual([row["name"] for row in repairs], ["z-broken", "severe-rejections", "partially-ingested", "a-partial"])
            self.assertFalse(known["https://example.org/disabled"])
            self.assertEqual(repairs[0]["last_run_started_at"], "2026-12-07T10:00:00Z")
            self.assertEqual(repairs[0]["evidence"], {
                "url": "https://example.org/z-broken",
                "status": "failed",
                "error": "403 Forbidden",
                "events_failed": 0,
            })

    def test_repair_queue_skips_pending_and_reopens_due_or_changed(self):
        today = date(2026, 12, 7)
        current = {"name": "broken", "last_run_started_at": "new", "evidence": {
            "status": "failed", "error": "403", "events_failed": 0,
        }}
        for status in ("drafted", "deferred"):
            previous = {**current, "status": status, "last_run_started_at": "old"}
            self.assertEqual(repair_queue([current], {"broken": previous}, today)[0], [])

            due = {**previous, "revisit": today.isoformat()}
            queue, pending = repair_queue([current], {"broken": due}, today)
            self.assertEqual(queue[0]["disposition"], "revisit_due")
            self.assertEqual(pending, [])

            changed = {**current, "evidence": {**current["evidence"], "error": "404"}}
            queue, _ = repair_queue([changed], {"broken": previous}, today)
            self.assertEqual(queue[0]["disposition"], "changed")

        legacy = {"status": "drafted", "last_run_started_at": "new"}
        queue, pending = repair_queue([current], {"broken": legacy}, today)
        self.assertEqual(queue, [])
        self.assertEqual(pending[0]["previous"], legacy)
        queue, _ = repair_queue([current], {"broken": {**legacy, "last_run_started_at": "old"}}, today)
        self.assertEqual(queue[0]["disposition"], "changed")
        queue, _ = repair_queue([current], {"broken": {**legacy, "status": "verified"}}, today)
        self.assertEqual(queue[0]["disposition"], "investigate")

    def test_keeps_repair_outcomes_separate_for_configs_on_the_same_feed(self):
        with tempfile.TemporaryDirectory() as directory:
            ledger = Path(directory) / "node.json"
            shared = "https://example.org/calendar?"
            record_batch(ledger, {"repairs": [
                {"name": "artists", "url": shared + "type=1", "status": "drafted"},
                {"name": "curators", "url": shared + "type=2", "status": "deferred"},
            ]})
            repairs = read_state(ledger)["repairs"]
            self.assertEqual(repairs["artists"]["status"], "drafted")
            self.assertEqual(repairs["curators"]["status"], "deferred")

    def test_validation_uses_absolute_paths_and_ignores_node_database_settings(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            draft = base / "draft.yaml"
            draft.touch()
            binary = base / "server"
            binary.write_text(
                '#!/usr/bin/env python3\n'
                'import os, sys\n'
                'from pathlib import Path\n'
                'assert "DATABASE_URL" not in os.environ and "ENV_FILE" not in os.environ\n'
                'assert Path.cwd() != Path(sys.argv[0]).parent\n'
                'assert sys.argv[1:4] == ["scrape", "source", "--source-file"]\n'
                'assert Path(sys.argv[4]).is_absolute() and Path(sys.argv[4]).is_file()\n'
                'assert sys.argv[5:] == ["--dry-run", "--verbose", "--limit", "5"]\n'
                'sys.exit(7)\n', encoding="utf-8"
            )
            binary.chmod(0o700)
            with patch.dict(os.environ, {"DATABASE_URL": "unused", "ENV_FILE": "unused"}):
                self.assertEqual(validate(str(binary), draft, 5), 7)

    def test_portable_recipes_use_local_identity_and_keep_drafts_disabled(self):
        config = recipe("bibliocommons", "https://seattle.bibliocommons.com/v2/events?types=old",
                        "spl-calendar", "education", "America/Los_Angeles", 4)
        self.assertEqual(config["url"], "https://gateway.bibliocommons.com/v2/libraries/seattle/rss/events")
        self.assertEqual(config["max_pages"], 4)
        self.assertEqual(config["timezone"], "America/Los_Angeles")
        self.assertFalse(config["enabled"])
        self.assertNotIn("suppress_review_warnings", config)
        config = recipe("wordpress-tribe", "https://example.org/calendar/?lang=fr&ical=0",
                        "example", "arts", "America/Toronto", None)
        self.assertEqual(config["url"], "https://example.org/calendar/?lang=fr&ical=1")
        self.assertEqual(config["extraction_method"], "ics")
        with self.assertRaises(ValueError):
            recipe("bibliocommons", "https://seattle.bibliocommons.com.example.org/v2/events",
                   "example", "arts", "America/Toronto", 4)


if __name__ == "__main__":
    unittest.main()
