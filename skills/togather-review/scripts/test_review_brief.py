"""Fixtures and safety checks for the review briefing workflow."""

from argparse import Namespace
from datetime import date, timedelta
from subprocess import CompletedProcess

import pytest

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


@pytest.fixture
def clusters():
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


def test_classify(clusters):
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


def test_family_requires_same_venue_and_nonoverlapping_dates():
    start = date(2027, 1, 5)
    first = series_cluster("First", start, name="Family")
    other_venue = series_cluster("Other", start, name="Family", venue="venue2")
    same_venue = series_cluster("Same", start, name="Family")

    result = brief.classify([first, other_venue, same_venue])

    assert [item["clusters"] for item in result["actions"]] == [[2]]
    assert result["review"] == [1, 3]
    assert result["flagged"][1]["kind"] == "family-dup-dates"


def test_queue_summarizes_and_keeps_mixed_batches_out(monkeypatch, capsys):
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

    monkeypatch.setattr(brief, "queue_items", lambda: items)
    monkeypatch.setattr(brief, "source_names", lambda: {"source1": "Listings", "source2": "Library"})
    monkeypatch.setattr(brief, "_item_detail", detail)

    brief.cmd_queue(Namespace())

    output = capsys.readouterr().out
    assert "QUEUE 3 pending" in output
    assert "missing_description 2" in output
    assert "Listings 2 [auto 1, decide 1]" in output
    assert "--warning missing_description --action approve" not in output
    assert "--source source1 --action approve" not in output
    assert "--source source2 --action approve --dry-run" in output
    assert "desc: A concert" in output
    assert "Match1" in output and "sim=0.98" in output
    assert "consolidate Match1 Event3 --transfer-occurrences --dry-run" in output
    assert "--name 'Artist'\"'\"'s concert' --action approve --dry-run" in output
    assert looked_up == [3]


def test_series_pages_all_clusters(monkeypatch, clusters):
    offsets = []

    def response(args):
        offset = int(args[args.index("--offset") + 1])
        offsets.append(offset)
        return ({"items": clusters[:2], "total_clusters": len(clusters), "truncated": True}
                if offset == 0 else
                {"items": clusters[2:], "total_clusters": len(clusters), "truncated": False})

    monkeypatch.setattr(brief, "server_json", response)
    assert brief.fetch_series(90) == clusters
    assert offsets == [0, 2]


def test_apply_bounds_retire_attempts_and_always_transfers(monkeypatch, tmp_path, capsys, clusters):
    monkeypatch.setattr(brief, "STATE", tmp_path, raising=False)
    state = {"node": brief.node_fingerprint(), "snapshot": brief.fingerprint(clusters),
             "actions": brief.classify(clusters)["actions"]}
    state["actions"][0].update(merged=0, transfer=False)
    brief.atomic_write_json(tmp_path / "plan.json", state)
    brief.atomic_write_json(tmp_path / "series.json", {"items": clusters})
    invocations = []

    def run(command, timeout):
        invocations.append(command)
        return CompletedProcess(command, returncode=1, stderr="admin response")

    monkeypatch.setattr(brief, "server_run", run)
    args = Namespace(plan=None, dry_run=True, budget=3, only=None, skip=None, cluster=None)

    with pytest.raises(SystemExit) as error:
        brief.cmd_apply(args)

    assert error.value.code == 1
    assert invocations == [["review", "consolidate", "FamilyA0", "FamilyA1", "FamilyB0", "FamilyB1",
                            "--transfer-occurrences", "--dry-run"]]
    output = capsys.readouterr().out
    assert "FAIL rank 1" in output and "BUDGET stop before rank 2" in output
    assert "budget_left=0" in output
    assert "admin response" not in output


def test_apply_rejects_wrong_node_before_any_server_command(monkeypatch, tmp_path, clusters):
    monkeypatch.setattr(brief, "STATE", tmp_path, raising=False)
    brief.atomic_write_json(tmp_path / "plan.json", {"node": "other-node"})

    with pytest.raises(ValueError, match="different TOGATHER_BASE_URL"):
        brief.cmd_apply(Namespace(plan=None, dry_run=False))
