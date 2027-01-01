"""Fixtures and safety checks for the review briefing workflow."""

from argparse import Namespace
from contextlib import redirect_stdout
from datetime import date, timedelta
from io import StringIO
from json import JSONDecodeError, dumps, loads
import os
from pathlib import Path
from shlex import split
from shutil import which
from subprocess import CompletedProcess, TimeoutExpired, run
from tempfile import TemporaryDirectory
from unittest import TestCase, skipUnless
from unittest.mock import patch

import review_brief as brief


def series_cluster(prefix, start, *, name=None, venue="venue1", **overrides):
    name = name or prefix
    return {
        "name": name,
        "venue": {"id": venue, "name": "Library"},
        "day_of_week": 2,
        "local_start_time": "18:00",
        "first_date": start.isoformat(),
        "last_date": (start + timedelta(days=7)).isoformat(),
        "members": [
            {"ulid": f"{prefix}{index}", "name": name,
             "start_date": (start + timedelta(days=7 * index)).isoformat(), "occurrence_count": 1}
            for index in range(2)
        ],
        "content_varies": False,
        "distinct_description_count": 1,
        "distinct_descriptions": ["A regular session"],
        **overrides,
    }


def sample_clusters():
    start = date(2027, 1, 5)
    items = [
        series_cluster("Single", start),
        series_cluster("FamilyA", start, name="Family"),
        series_cluster("FamilyB", start + timedelta(days=28), name="Family"),
        series_cluster("Topup", start),
        series_cluster("DupDates", start),
        series_cluster("Varies", start, content_varies=True,
                       distinct_description_count=2, distinct_descriptions=["Week 1", "Week 2"]),
        series_cluster("Drift", start),
    ]
    items[3]["members"][1]["occurrence_count"] = 4
    items[4]["members"][1]["start_date"] = items[4]["members"][0]["start_date"]
    items[4]["members"][0]["occurrence_count"] = 2
    items[6]["members"][1]["name"] = "Drift part II"
    return items


class ReviewBriefTests(TestCase):
    def test_classify(self):
        clusters = sample_clusters()
        result = brief.classify(clusters)
        actions = result["actions"]

        assert [(item["rank"], item["kind"], item["clusters"]) for item in actions] == [
            (1, "clean-family", [2, 3]), (2, "clean-single", [1]), (3, "topup", [4]),
        ]
        assert actions[0]["canonical"] == "FamilyA0"
        assert actions[0]["retire"] == ["FamilyA1", "FamilyB0", "FamilyB1"]
        assert actions[2]["canonical"] == "Topup1"
        assert result["review"] == [5, 6, 7]
        assert [result["flagged"][index]["kind"] for index in result["review"]] == [
            "topup-dup-dates", "content-varies", "name-drifting",
        ]

    def test_family_requires_same_venue_and_nonoverlapping_dates(self):
        start = date(2027, 1, 5)
        first = series_cluster("First", start, name="Family")
        other_venue = series_cluster("Other", start, name="Family", venue="venue2")
        same_venue = series_cluster("Same", start, name="Family")

        result = brief.classify([first, other_venue, same_venue])

        assert [item["clusters"] for item in result["actions"]] == [[2]]
        assert result["review"] == [1, 3]
        assert result["flagged"][1]["kind"] == "family-dup-dates"

    def test_queue_summarizes_and_keeps_mixed_batches_out(self):
        items = [
            {"id": 1, "sourceId": "source1", "warnings": [{"code": "missing_description"}]},
            {"id": 2, "sourceId": "source2", "warnings": [{"code": "cross_week_series_companion"}]},
            {"id": 3, "eventId": "Event3", "eventName": "Artist's concert", "sourceId": "source1",
             "eventStartTime": "2027-01-06T18:00:00-05:00", "warnings": [
                 {"code": "missing_description"},
                 {"code": "potential_duplicate", "details": {"matches": [
                     {"ulid": "Match1", "name": "Artist's concert", "location": {"name": "Library"},
                      "startDate": "2027-01-06T18:00:00-05:00", "similarity": 0.98},
                 ]}},
             ]},
        ]
        looked_up = []

        def detail(item_id):
            looked_up.append(item_id)
            return {"venue": "Library", "description": "A concert"}

        captured = StringIO()
        with (
            patch.object(brief, "queue_items", return_value=items),
            patch.object(brief, "source_names", return_value={"source1": "Listings", "source2": "Library"}),
            patch.object(brief, "_item_detail", side_effect=detail),
            redirect_stdout(captured),
        ):
            brief.cmd_queue(Namespace())

        output = captured.getvalue()
        self.assertIn("QUEUE 3 pending", output)
        self.assertIn("missing_description 2", output)
        self.assertIn("Listings 2 [auto 1, decide 1]", output)
        self.assertNotIn("--warning missing_description --action approve", output)
        self.assertNotIn("--source source1 --action approve", output)
        self.assertIn("--source source2 --action approve --dry-run", output)
        self.assertIn("desc: A concert", output)
        assert "Match1" in output and "sim=0.98" in output
        self.assertIn("consolidate Match1 Event3 --transfer-occurrences --dry-run", output)
        self.assertIn("--name 'Artist'\"'\"'s concert' --action approve --dry-run", output)
        assert looked_up == [3]

    def test_closure_judgment_excludes_all_matching_approval_selectors(self):
        items = [
            {"id": 1, "eventName": "Closed", "sourceId": "source1", "warnings": [{"code": "missing_description"}]},
            {"id": 2, "eventName": "Closed for the holidays", "warnings": [{"code": "missing_description"}]},
            {"id": 3, "eventName": "Closed for", "sourceId": "source2", "warnings": [{"code": "low_confidence"}]},
            {"id": 4, "eventName": "Concert", "sourceId": "source1", "warnings": [{"code": "cross_week_series_companion"}]},
        ]
        captured = StringIO()
        with (patch.object(brief, "queue_items", return_value=items),
              patch.object(brief, "source_names", return_value={}),
              patch.object(brief, "_item_detail", return_value={}), redirect_stdout(captured)):
            brief.cmd_queue(Namespace())
        output = captured.getvalue()
        self.assertIn("closure notice", output)
        self.assertIn("./server review check 1 --json | jq", output)
        self.assertIn("./server review reject 1 --reason", output)
        self.assertNotIn("--warning missing_description --action approve", output)
        self.assertNotIn("--source source1 --action approve", output)
        self.assertNotIn("--name 'Closed for' --action approve", output)

    @skipUnless(which("jq"), "jq is required for the operator preview")
    def test_closure_preview_reads_the_detail_payload(self):
        item = {"id": 42, "eventName": "Closed", "warnings": [{"code": "missing_description"}]}
        captured = StringIO()
        with redirect_stdout(captured):
            brief.print_duplicate_evidence([item], {}, [item])
        preview = captured.getvalue().split("inspect: ", 1)[1].split("  →", 1)[0]
        jq = split(preview.split(" | jq ", 1)[1])
        detail = {
            "id": 42,
            "eventId": "evt_closed",
            "original": {
                "name": "Closed",
                "url": "https://user:secret@example.org/events/closed-new-year?private=secret",
                "source": {"url": "https://example.org/events#secret"},
            },
            "normalized": {},
        }
        expected = {
            "name": "Closed",
            "eventUrl": "https://example.org/events/closed-new-year",
            "sourceUrl": "https://example.org/events",
            "description": None,
        }
        for normalized, description in (({}, None), ({"description": "Holiday shutdown"}, "Holiday shutdown")):
            with self.subTest(description=description):
                detail["normalized"] = normalized
                result = run(["jq", *jq], input=dumps(detail), text=True, capture_output=True, check=True)
                self.assertEqual(loads(result.stdout), {**expected, "description": description})

    def test_closure_title_detection_is_conservative(self):
        for title in ("Closed", "CLOSED FOR NEW YEAR'S DAY", "Closed for the holidays", "Closed for holidays", "Temporarily closed", "Closed for New Year’s Eve 2027", "Closed for the day", "We are closed"):
            with self.subTest(title=title):
                self.assertTrue(brief.is_closure_title(title))
        for title in ("Closed for Maintenance: A Play", "Closed for the Day: An Exhibition", "Cancelled Concert", "Sold Out", "The Closed Door"):
            with self.subTest(title=title):
                self.assertFalse(brief.is_closure_title(title))
        item = {"id": 8, "eventName": "Concert", "warnings": [{"code": "low_confidence"}]}
        captured = StringIO()
        with (patch.object(brief, "queue_items", return_value=[item]),
              patch.object(brief, "source_names", return_value={}),
              patch.object(brief, "_item_detail", return_value={"description": "Cancelled; venue closed for the day"}),
              redirect_stdout(captured)):
            brief.cmd_queue(Namespace())
        self.assertNotIn("closure notice", captured.getvalue())
        self.assertIn("--name Concert --action approve", captured.getvalue())

    def test_url_closure_candidates_hide_credentials_and_block_batches(self):
        items = [
            {"id": 10, "eventName": "Holiday notice", "sourceId": "src", "eventUrl": "https://user:secret@example.org/events/closed-new-year?token=secret#secret", "warnings": [{"code": "missing_description"}]},
            {"id": 11, "eventName": "Concert", "sourceId": "src", "warnings": [{"code": "missing_description"}]},
        ]
        captured = StringIO()
        with (patch.object(brief, "queue_items", return_value=items),
              patch.object(brief, "source_names", return_value={}), redirect_stdout(captured)):
            brief.cmd_queue(Namespace())
        output = captured.getvalue()
        self.assertIn("URL path: /events/closed-new-year", output)
        self.assertNotIn("secret", output)
        self.assertIn("review check 10 --json", output)
        self.assertNotIn("--warning missing_description --action approve", output)
        self.assertNotIn("--source src --action approve", output)
        for url in ("https://closed-example.org/events/show", "https://example.org/events/show?next=/closed-venue", "https://example.org/not-closed-venue"):
            self.assertFalse(brief.is_closure_candidate({"sourceUrl": url}))

    def test_feed_schedule_warning_shows_proposal_without_approval(self):
        item = {"id": 20, "eventName": "Choir", "warnings": [{"code": "feed_schedule_changed", "message": "Proposed venue: Hall.", "details": {"proposedSlots": ["2027-01-01 10:00", "2027-01-02 10:00"]}}]}
        captured = StringIO()
        with (patch.object(brief, "queue_items", return_value=[item]),
              patch.object(brief, "source_names", return_value={}),
              patch.object(brief, "_item_detail") as detail, redirect_stdout(captured)):
            brief.cmd_queue(Namespace())
        detail.assert_not_called()
        output = captured.getvalue()
        self.assertIn("Proposed venue: Hall", output)
        self.assertIn("proposed slots: 2027-01-01 10:00", output)
        self.assertIn("resolve feed schedule change before approval", output)
        self.assertNotIn("--action approve", output)

    def test_series_pages_all_clusters(self):
        clusters = sample_clusters()
        offsets = []

        def response(args):
            offset = int(args[args.index("--offset") + 1])
            offsets.append(offset)
            return ({"items": clusters[:2], "total_clusters": len(clusters), "truncated": True}
                    if offset == 0 else
                    {"items": clusters[2:], "total_clusters": len(clusters), "truncated": False})

        with patch.object(brief, "server_json", side_effect=response):
            self.assertEqual(brief.fetch_series(90), clusters)
        assert offsets == [0, 2]

    def test_place_duplicate_needs_judgment_and_has_venue_evidence(self):
        item = {
            "id": 5, "eventId": "Event5", "eventName": "Matinee", "sourceId": "source5",
            "warnings": [{"code": "place_possible_duplicate", "details": {
                "new_place_name": "New Library", "new_place_street": "99 Main St",
                "matches": [{"ulid": "Venue5", "name": "Library", "address_street": "100 Main St", "similarity": 0.93}],
            }}],
        }
        captured = StringIO()
        with (
            patch.object(brief, "queue_items", return_value=[item]),
            patch.object(brief, "source_names", return_value={"source5": "Listings"}),
            patch.object(brief, "_item_detail", return_value={}),
            redirect_stdout(captured),
        ):
            brief.cmd_queue(Namespace())

        output = captured.getvalue()
        self.assertIn("Listings 1 [auto 0, decide 1]", output)
        self.assertIn("venue to check: New Library @ 99 Main St", output)
        self.assertIn("similar venue: Library @ 100 Main St sim=0.93", output)
        self.assertNotIn("--warning place_possible_duplicate", output)
        self.assertNotIn("--source source5", output)
        self.assertNotIn("review consolidate", output)
        self.assertIn("if venue verified: ./server review batch --name Matinee --action approve --dry-run", output)
        self.assertIn("if wrong venue: ./server review batch --name Matinee --action reject", output)
        self.assertIn("--reason '<verified wrong venue>' --dry-run", output)
        captured = StringIO()
        with patch.object(brief, "_item_detail", return_value={}), redirect_stdout(captured):
            brief.print_duplicate_evidence([item], {}, [item, {"eventName": "Matinee special"}])
        self.assertIn("if venue verified: no unique name batch", captured.getvalue())
        self.assertIn("if wrong venue: no unique name batch", captured.getvalue())

    def test_queue_keeps_counts_when_source_names_are_invalid_json(self):
        item = {"id": 1, "sourceId": "source1", "warnings": [{"code": "missing_description"}]}
        captured = StringIO()
        with (
            patch.object(brief, "queue_items", return_value=[item]),
            patch.object(brief, "source_names", side_effect=JSONDecodeError("invalid JSON", "", 0)),
            redirect_stdout(captured),
        ):
            brief.cmd_queue(Namespace())

        output = captured.getvalue()
        self.assertIn("source names unavailable", output)
        self.assertIn("source1 1 [auto 1, decide 0]", output)
        self.assertIn("--warning missing_description --action approve --dry-run", output)

    def write_plan(self, clusters):
        directory = TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        path = Path(directory.name)
        state = {
            "node": brief.node_fingerprint(), "snapshot": brief.fingerprint(clusters),
            **brief.classify(clusters),
        }
        brief.atomic_write_json(path / "plan.json", state)
        brief.atomic_write_json(path / "series.json", {"items": clusters})
        return path, state

    def test_apply_bounds_retire_attempts_and_always_transfers(self):
        path, state = self.write_plan(sample_clusters())
        state["actions"][0].update(merged=0, transfer=False)
        brief.atomic_write_json(path / "plan.json", state)
        captured = StringIO()
        args = Namespace(plan=path / "plan.json", dry_run=True, budget=3, only=None, skip=None, cluster=None)
        with (
            patch.object(brief, "server_run", return_value=CompletedProcess([], 1, stderr="admin response")) as run,
            redirect_stdout(captured),
            self.assertRaises(SystemExit) as error,
        ):
            brief.cmd_apply(args)

        self.assertEqual(error.exception.code, 1)
        run.assert_called_once_with(
            ["review", "consolidate", "FamilyA0", "FamilyA1", "FamilyB0", "FamilyB1",
             "--transfer-occurrences", "--dry-run"], timeout=300,
        )
        output = captured.getvalue()
        self.assertIn("FAIL rank 1", output)
        self.assertIn("admin response", output)
        self.assertIn("budget_left=0", output)

    def test_apply_rejects_wrong_node_before_any_server_command(self):
        path, state = self.write_plan(sample_clusters())
        state["node"] = "other-node"
        brief.atomic_write_json(path / "plan.json", state)
        with patch.object(brief, "server_run") as run:
            with self.assertRaisesRegex(ValueError, "different TOGATHER_BASE_URL"):
                brief.cmd_apply(Namespace(plan=path / "plan.json", dry_run=False))
        run.assert_not_called()

    def test_apply_skips_oversized_action_and_does_not_repeat_successes(self):
        start = date(2027, 1, 5)
        clusters = [series_cluster(f"Big{i}", start + timedelta(weeks=i * 2), name="Big") for i in range(3)]
        clusters += [series_cluster("SmallA", start), series_cluster("SmallB", start)]
        path, state = self.write_plan(clusters)
        self.assertEqual([len(item["retire"]) for item in state["actions"]], [5, 1, 1])
        args = Namespace(plan=path / "plan.json", dry_run=False, budget=4, only=None, skip=None, cluster=None)
        captured = StringIO()
        with (
            patch.object(brief, "server_run", return_value=CompletedProcess([], 0)) as run,
            redirect_stdout(captured),
        ):
            brief.cmd_apply(args)
            brief.cmd_apply(args)

        self.assertEqual([call.args[0][2] for call in run.call_args_list], ["SmallA0", "SmallB0"])
        self.assertIn("budget_left=2", captured.getvalue())

    def test_apply_dry_run_preserves_plan_and_uncertain_action_is_not_reissued(self):
        path, _ = self.write_plan(sample_clusters())
        plan = path / "plan.json"
        original = plan.read_bytes()
        args = Namespace(plan=plan, dry_run=True, budget=3, only=[1], skip=None, cluster=None)
        with (
            patch.object(brief, "server_run", return_value=CompletedProcess([], 0)) as run,
            redirect_stdout(StringIO()),
        ):
            brief.cmd_apply(args)
        run.assert_called_once()
        self.assertEqual(plan.read_bytes(), original)

        args.dry_run = False

        def timeout_while_claimed(command, timeout):
            checkpoints = loads(plan.read_text(encoding="utf-8"))["apply_state"]
            self.assertEqual(len(checkpoints), 1)
            self.assertTrue(next(iter(checkpoints.values())).startswith("in_flight"))
            raise TimeoutExpired(command, timeout)

        with (
            patch.object(brief, "server_run", side_effect=timeout_while_claimed) as run,
            redirect_stdout(StringIO()),
        ):
            with self.assertRaises(SystemExit):
                brief.cmd_apply(args)
            brief.cmd_apply(args)
        run.assert_called_once()

    def test_server_error_detail_is_bounded_and_redacted(self):
        text = (
            "node error\nAuthorization: Bearer bearer-fixture "
            "https://user:password@node.invalid/path?token=query-fixture "
            "key-fixture " + "x" * 400
        )
        with patch.dict(os.environ, {"TOGATHER_ADMIN_API_KEY": "key-fixture"}):
            detail = brief.safe_server_detail(text)
        self.assertIn("node error", detail)
        for secret in ("bearer-fixture", "password", "query-fixture", "key-fixture"):
            with self.subTest(secret=secret):
                self.assertNotIn(secret, detail)
        self.assertNotIn("\n", detail)
        self.assertLessEqual(len(detail), 300)

    def test_series_gateway_timeout_advises_narrower_window_without_replacing_plan(self):
        path, _ = self.write_plan(sample_clusters())
        original = (path / "plan.json").read_bytes()
        for error in (RuntimeError("server returned 504"), TimeoutExpired("server", 180)):
            with (
                self.subTest(error=type(error).__name__),
                patch.object(brief, "STATE", path, create=True),
                patch.object(brief, "fetch_series", side_effect=error),
                self.assertRaisesRegex(RuntimeError, "smaller --days window"),
            ):
                brief.cmd_series(Namespace(cluster=None, json_file=None, days=90, min_events=3))
            self.assertEqual((path / "plan.json").read_bytes(), original)

    def test_judged_companion_retains_related_event_evidence(self):
        item = {
            "id": 6, "eventId": "Event304", "eventName": "Weekly choir",
            "warnings": [{"code": "low_confidence"}, {"code": "cross_week_series_companion"}],
        }
        captured = StringIO()
        with (
            patch.object(brief, "queue_items", return_value=[item]),
            patch.object(brief, "source_names", return_value={}),
            patch.object(brief, "_item_detail", return_value={
                "matches": [{"ulid": "Event300", "similarity": 0.80}],
            }),
            redirect_stdout(captured),
        ):
            brief.cmd_queue(Namespace())
        self.assertIn("vs Event300", captured.getvalue())
        self.assertIn("sim=0.80", captured.getvalue())
        self.assertIn("consolidate Event300 Event304 --transfer-occurrences --dry-run", captured.getvalue())

    def test_apply_local_launch_failure_unclaims_action_for_retry(self):
        path, _ = self.write_plan(sample_clusters())
        plan = path / "plan.json"
        args = Namespace(plan=plan, dry_run=False, budget=3, only=[1], skip=None, cluster=None)
        for env, error in [({}, "TOGATHER_ADMIN_API_KEY"), ({"TOGATHER_ADMIN_API_KEY": "fixture-key"}, "could not launch")]:
            with (
                self.subTest(error=error),
                patch.dict(os.environ, env, clear=True),
                patch.object(brief, "REPO", path, create=True),
                self.assertRaisesRegex(brief.ServerLaunchError, error),
            ):
                brief.cmd_apply(args)
            self.assertFalse(loads(plan.read_text(encoding="utf-8"))["apply_state"])

        with (
            patch.object(brief, "server_run", return_value=CompletedProcess([], 0)) as run,
            redirect_stdout(StringIO()),
        ):
            brief.cmd_apply(args)
        run.assert_called_once()
