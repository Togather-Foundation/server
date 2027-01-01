#!/usr/bin/env python3
"""Compact operator briefs for the Togather review pass.

Subcommands:
  queue   pending review-queue summary: counts by warning and source, plus one
          line per item with its duplicate matches (no raw JSON in context).
  series  pull every weekly-series cluster, classify mechanically, write a
          consolidation plan, and print only the short list that needs a human
          judgement.
  apply   execute a plan (dry-run optional) inside the per-pass consolidation
          budget.

The script reads TOGATHER_ADMIN_API_KEY / TOGATHER_BASE_URL from the environment
and drives the repo's ./server binary.
"""
from __future__ import annotations

import argparse
import errno
import fcntl
import hashlib
import json
import os
import re
import shlex
import subprocess
import sys
import tempfile
import time
from collections import Counter, defaultdict
from datetime import datetime
from pathlib import Path
from urllib.parse import quote, quote_plus, urlsplit

REPO: Path
STATE: Path
AUTO_WARNINGS = {"missing_description", "cross_week_series_companion"}
EVENT_DUPLICATE_WARNINGS = {"potential_duplicate", "near_duplicate_of_new_event"}


class ServerLaunchError(RuntimeError):
    """Local failure before the server CLI could send a request."""


def server_run(args: list[str], timeout: int = 180) -> subprocess.CompletedProcess:
    if not os.environ.get("TOGATHER_ADMIN_API_KEY"):
        raise ServerLaunchError("set TOGATHER_ADMIN_API_KEY in the environment")
    # The CLI loads configuration relative to its working directory. Run from
    # an empty directory so the brief uses only the caller's environment.
    try:
        workspace = tempfile.TemporaryDirectory(prefix="togather-review-")
    except OSError as error:
        raise ServerLaunchError("could not create a working directory for the server CLI") from error
    with workspace as workdir:
        try:
            return subprocess.run([str(REPO / "server"), *args], cwd=workdir,
                                  capture_output=True, text=True, timeout=timeout, check=False)
        except OSError as error:
            if error.errno in {errno.ENOENT, errno.ENOTDIR, errno.EACCES, errno.ENOEXEC}:
                raise ServerLaunchError("could not launch the repo's server executable") from error
            raise


def server_json(args: list[str]):
    proc = server_run([*args, "--json"])
    if proc.returncode:
        detail = safe_server_detail(proc.stderr)
        suffix = f": {detail}" if detail else ""
        raise RuntimeError(f"server review {args[1]} failed (exit {proc.returncode}){suffix}")
    return json.loads(proc.stdout)


def _short(value, limit: int) -> str:
    printable = "".join(char if char.isprintable() else " " for char in str(value or ""))
    text = " ".join(printable.split())
    return text if len(text) <= limit else text[: limit - 1].rstrip() + "…"


def safe_server_detail(value: str | None) -> str:
    """Bound server diagnostics after removing common credential-bearing forms."""
    text = str(value or "")
    key = os.environ.get("TOGATHER_ADMIN_API_KEY")
    if key:
        for form in (key, quote(key, safe=""), quote_plus(key)):
            text = text.replace(form, "[redacted]")
    # URLs in errors can contain user credentials or signed paths and queries.
    text = re.sub(r"https?://[^\s<>]+", "[redacted URL]", text, flags=re.I)
    text = re.sub(r"\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+", r"\1 [redacted]", text, flags=re.I)
    return _short(text, 300)


def _plural(count: int, word: str = "items") -> str:
    return f"{count} {word if count != 1 else word[:-1]}"


def source_names() -> dict[str, str]:
    """Resolve source IDs through the admin provenance sources listing."""
    names = {}
    for offset in range(0, 100_000, 200):
        page = server_json(["review", "sources", "--include-empty",
                            "--limit", "200", "--offset", str(offset)]) or []
        names.update({item["id"]: item["name"] for item in page})
        if len(page) < 200:
            return names
    raise RuntimeError("review sources did not end")


def queue_items() -> list[dict]:
    # Queue offset is applied after fetching. Zero retrieves the complete queue.
    return server_json(["review", "queue", "--status", "pending", "--limit", "0"]) or []


def _item_detail(item_id: int) -> dict:
    """review check --json for one pending item: original venue + description head."""
    try:
        detail = server_json(["review", "check", str(item_id)])
    except (RuntimeError, ValueError, OSError, subprocess.TimeoutExpired):
        return {}
    if not isinstance(detail, dict):
        return {}
    original = detail.get("original") or {}
    normalized = detail.get("normalized") or {}
    location = normalized.get("location") or original.get("location")
    venue = location.get("name") if isinstance(location, dict) else location if isinstance(location, str) else None
    return {"venue": venue, "description": normalized.get("description") or original.get("description"),
            "matches": detail.get("relatedEvents") or []}


def warning_codes(item: dict) -> set[str]:
    return {warning["code"] for warning in item.get("warnings") or []}


def is_closure_title(name: str) -> bool:
    """Identify standalone closure notices, without interpreting event descriptions."""
    title = " ".join((name or "").split()).casefold().replace("’", "'")
    return bool(re.fullmatch(
        r"(?:temporarily |we are )?closed(?: for (?:(?:the )?holidays|the day|"
        r"new year's (?:day|eve)(?: \d{4})?))?[.!]?", title
    ))


def closure_url_path(item: dict) -> str:
    """Return URL path evidence only; never expose credentials, query or fragment."""
    for key in ("eventUrl", "sourceUrl"):
        value = item.get(key)
        if not isinstance(value, str):
            continue
        try:
            path = urlsplit(value).path
        except ValueError:
            continue
        if any(part.casefold().startswith("closed-") for part in path.split("/") if part):
            return path
    return ""


def is_closure_candidate(item: dict) -> bool:
    return is_closure_title(item.get("eventName") or "") or bool(closure_url_path(item))


def print_place_evidence(warning: dict) -> None:
    details = warning.get("details") or {}
    incoming = ", ".join(details[key] for key in ("new_place_street", "new_place_locality") if details.get(key))
    print(f"      venue to check: {_short(details.get('new_place_name'), 60) or '-'} @ {_short(incoming, 85) or '-'}")
    matches = details.get("matches") or []
    for match in matches[:4]:
        address = ", ".join(match[key] for key in ("address_street", "address_locality") if match.get(key))
        similarity = match.get("similarity")
        score = f" sim={similarity:.2f}" if isinstance(similarity, (int, float)) else ""
        print(f"      similar venue: {_short(match.get('name'), 60) or '-'} @ {_short(address, 85) or '-'}{score}")
    if len(matches) > 4:
        print(f"      ({len(matches) - 4} more venue matches in the review item)")
    print("      review venue identity before approving the event")


def print_feed_schedule_evidence(warning: dict) -> None:
    message = safe_server_detail(warning.get("message"))
    if message:
        print(f"      feed change: {message}")
    slots = (warning.get("details") or {}).get("proposedSlots") or []
    if slots and "Proposed slots:" not in message:
        summary = ", ".join(_short(safe_server_detail(slot), 60) for slot in slots[:3])
        remaining = f" ({len(slots) - 3} more in review detail)" if len(slots) > 3 else ""
        print(f"      proposed slots: {summary}{remaining}")
    print("      resolve feed schedule change before approval")


def print_duplicate_evidence(items: list[dict], names: dict[str, str], all_items: list[dict]) -> None:
    for item in items:
        codes = warning_codes(item)
        if is_closure_candidate(item):
            item_id = str(item["id"])
            path = closure_url_path(item)
            evidence = f"; URL path: {_short(path, 100)}" if path else ""
            action = ("resolve feed schedule change first" if "feed_schedule_changed" in codes else
                      f"if confirmed: ./server review reject {item_id} --reason 'venue closure notice'")
            fields = (
                'def public_url: if type == "string" then split("#")[0] | split("?")[0] '
                '| sub("^(?<scheme>[^/:]+://|//)[^/]*@"; .scheme) else null end; '
                '{name: (.normalized.name // .original.name), '
                'eventUrl: ((.normalized.url // .original.url) | public_url), '
                'sourceUrl: ((.normalized.source.url // .original.source.url) | public_url), '
                'description: (.normalized.description // .original.description)}'
            )
            preview = f"./server review check {item_id} --json | jq {shlex.quote(fields)}"
            print(f" {item_id}  possible closure notice: {_short(item.get('eventName'), 70)}{evidence}  "
                  f"inspect: {preview}  →  {action}")
            for warning in item.get("warnings") or []:
                if warning["code"] == "feed_schedule_changed":
                    print_feed_schedule_evidence(warning)
            continue
        source_id = item.get("sourceId") or ""
        who = names.get(source_id, source_id[:8])
        when = item.get("eventStartTime") or "-"
        name = item.get("eventName") or ""
        detail = {} if codes == {"feed_schedule_changed"} else _item_detail(item["id"])
        venue = _short(detail.get("venue"), 60) or "-"
        print(f" {item['id']}  {', '.join(sorted(codes))}  {_short(name, 70)} @ {venue}  {when}  {_short(who, 60)}")
        if detail.get("description"):
            print(f"      desc: {_short(detail['description'], 150)}")

        # review check supplies related event IDs. Warning matches are also
        # events only for the two event-duplicate warning codes.
        matches = {match["ulid"]: match for match in detail.get("matches", []) if match.get("ulid")}
        for warning in item.get("warnings") or []:
            if warning["code"] == "feed_schedule_changed":
                print_feed_schedule_evidence(warning)
            if warning["code"] == "place_possible_duplicate":
                print_place_evidence(warning)
            if warning["code"] not in EVENT_DUPLICATE_WARNINGS:
                continue
            for match in (warning.get("details") or {}).get("matches") or []:
                if match.get("ulid"):
                    matches.setdefault(match["ulid"], {}).update(match)
        for ulid, match in sorted(matches.items()):
            venue = match.get("venueName") or (match.get("location") or {}).get("name") or "-"
            occurrences = match.get("occurrences") or []
            when = match.get("startDate") or (occurrences[0].get("startTime") if occurrences else "-")
            similarity = match.get("similarity")
            sim = f" sim={similarity:.2f}" if isinstance(similarity, (int, float)) else ""
            print(f"      vs {ulid}  {_short(match.get('name'), 60)} @ {_short(venue, 60)} {when}{sim}")
            if item.get("eventId") and ulid != item["eventId"]:
                command = ["./server", "review", "consolidate", ulid, item["eventId"],
                           "--transfer-occurrences", "--dry-run"]
                print(f"         if same event: {shlex.join(command)}")
        if "feed_schedule_changed" in codes:
            continue
        same_name = [entry for entry in all_items if name.lower() in (entry.get("eventName") or "").lower()]
        place_warning = "place_possible_duplicate" in codes
        condition = "if distinct"
        if place_warning:
            condition = "if distinct and venue verified" if matches else "if venue verified"
        if name.strip() and name.isprintable() and len(same_name) == 1:
            batch = ["./server", "review", "batch", "--name", name]
            approve = [*batch, "--action", "approve", "--dry-run"]
            print(f"         {condition}: {shlex.join(approve)}")
            if place_warning:
                reject = [*batch, "--action", "reject", "--reason", "<verified wrong venue>", "--dry-run"]
                print(f"         if wrong venue: {shlex.join(reject)} # replace the reason with your evidence")
        else:
            print(f"         {condition}: no unique name batch; inspect the matching queue items")
            if place_warning:
                print("         if wrong venue: no unique name batch for rejection")


def cmd_queue(args: argparse.Namespace) -> None:
    items = queue_items()
    print(f"QUEUE {len(items)} pending")
    if not items:
        return
    try:
        names = source_names()
    except (OSError, RuntimeError, ValueError, KeyError, TypeError, subprocess.TimeoutExpired):
        print("  source names unavailable; showing IDs")
        names = {}
    by_warning = Counter()
    by_source: dict[str, list[dict]] = defaultdict(list)
    judged = []
    for item in items:
        codes = warning_codes(item)
        by_warning.update(codes)
        by_source[item.get("sourceId") or ""].append(item)
        if is_closure_candidate(item) or not codes or not codes <= AUTO_WARNINGS:
            judged.append(item)
    judged_ids = {item["id"] for item in judged}
    judged_warnings = set().union(*(warning_codes(item) for item in judged))
    warnings = sorted(by_warning.items(), key=lambda pair: (-pair[1], pair[0]))
    print("  by warning: " + ", ".join(f"{code} {count}" for code, count in warnings))
    commands = []
    for code, count in warnings:
        if code in AUTO_WARNINGS and code not in judged_warnings:
            commands.append(f"./server review batch --warning {code} --action approve --dry-run  # {_plural(count)}")
    source_bits = []
    for source_id, group in sorted(by_source.items(), key=lambda pair: (-len(pair[1]), pair[0])):
        name = _short(names.get(source_id) or source_id[:8] or "?", 70)
        decide = sum(item["id"] in judged_ids for item in group)
        source_bits.append(f"{name} {len(group)} [auto {len(group) - decide}, decide {decide}]")
        if not decide and source_id:
            command = shlex.join(["./server", "review", "batch", "--source", source_id,
                                  "--action", "approve", "--dry-run"])
            commands.append(f"{command}  # {name}, {_plural(len(group))}")
    print("  by source: " + ", ".join(source_bits))
    if commands:
        print("  ready batches (review dry-run selection before applying):")
        for line in commands:
            print("    " + line)
    if judged:
        print(f"  needs a decision ({len(judged)}):")
        print_duplicate_evidence(judged, names, items)


# --------------------------------------------------------------------------- series


def normalized_name(name: str) -> str:
    return " ".join(name.split()).casefold()


def cluster_label(cluster: dict) -> str:
    return f"{cluster['name']} @ {(cluster.get('venue') or {}).get('name') or '?'}"


def shared_dates(members: list[dict]) -> list:
    # A different start time on the same calendar date can be a separate
    # session and deserves inspection.
    dates = Counter(datetime.fromisoformat(member["start_date"].replace("Z", "+00:00")).date()
                    for member in members)
    return sorted(date for date, count in dates.items() if count > 1)


def make_action(kind: str, label: str, indexes: list[int], members: list[dict]) -> dict:
    ordered = sorted(members, key=lambda member: (-(member.get("occurrence_count") or 0),
                                                   member.get("start_date") or "", member["ulid"]))
    return {"kind": kind, "label": label, "clusters": indexes,
            "canonical": ordered[0]["ulid"], "retire": [member["ulid"] for member in ordered[1:]],
            "merged": len(ordered) - 1}


def classify(clusters: list[dict]) -> dict:
    """Split candidates into planned consolidations and clusters requiring judgment."""
    families = defaultdict(list)
    actions = []
    flagged = {}
    member_counts = Counter(member["ulid"] for cluster in clusters for member in cluster.get("members") or [])

    def flag(index, kind, note):
        flagged[index] = {"kind": kind, "note": note}

    for index, cluster in enumerate(clusters, 1):
        members = cluster.get("members") or []
        venue_id = (cluster.get("venue") or {}).get("id")
        name = normalized_name(cluster["name"])
        if len(members) < 2 or not name or not venue_id:
            flag(index, "incomplete", "missing member, name, or venue identity")
        elif any(member_counts[member["ulid"]] > 1 for member in members):
            flag(index, "overlapping-members", "an event appears more than once in the scan")
        elif any(normalized_name(member.get("name") or "") != name for member in members):
            flag(index, "name-drifting", "member names differ")
        elif cluster.get("content_varies") is not False or cluster.get("descriptions_truncated"):
            flag(index, "content-varies", "descriptions differ or evidence is incomplete")
        elif cluster.get("gap_bridged"):
            flag(index, "gap-bridged", "series crosses a flagged date gap")
        elif any(not member.get("start_date") or not member.get("occurrence_count") for member in members):
            flag(index, "incomplete", "missing date or occurrence count")
        elif dates := shared_dates(members):
            flag(index, "topup-dup-dates", f"members share start date {dates[0]}; decide canonical/transfer manually")
        elif sum(member["occurrence_count"] > 1 for member in members) > 1:
            flag(index, "multiple-series", "multiple multi-occurrence members; check their occurrence dates")
        elif all(member["occurrence_count"] == 1 for member in members) and cluster.get("distinct_description_count") == 1:
            # Only cross a cluster boundary when stable identity, schedule, and
            # description all agree across the family.
            key = (name, venue_id, cluster.get("day_of_week"), cluster.get("local_start_time"),
                   tuple(cluster.get("distinct_descriptions") or []))
            if key[2] is None or not key[3] or not key[4]:
                key = (index,)
            families[key].append(index)
        else:
            actions.append(make_action("topup", cluster_label(cluster), [index], members))

    for indexes in families.values():
        members = [member for index in indexes for member in clusters[index - 1]["members"]]
        if dates := shared_dates(members):
            for index in indexes:
                flag(index, "family-dup-dates", f"family members share start date {dates[0]}; inspect the clusters together")
            continue
        kind = "clean-family" if len(indexes) > 1 else "clean-single"
        actions.append(make_action(kind, cluster_label(clusters[indexes[0] - 1]), indexes, members))

    actions.sort(key=lambda action: (-action["merged"], action["label"], action["canonical"]))
    for rank, action in enumerate(actions, 1):
        action["rank"] = rank
    return {"actions": actions, "review": sorted(flagged), "flagged": flagged}


def fetch_series(days: int, min_events: int = 3) -> list[dict]:
    items: list[dict] = []
    offset = 0
    expected_total = None
    while True:
        page = server_json(["review", "series", "--days", str(days), "--min-events", str(min_events),
                            "--limit", "100", "--offset", str(offset)])
        page_items = page["items"] or []
        if expected_total is None:
            expected_total = page["total_clusters"]
        items.extend(page_items)
        if page["total_clusters"] != expected_total or not page_items and page["truncated"]:
            raise RuntimeError("series pagination changed during the scan; rerun series")
        if not page["truncated"]:
            if len(items) != expected_total:
                raise RuntimeError("series pagination ended early; rerun series")
            break
        offset += len(page_items)
    return items


def _differing_tail(reference: str, text: str, width: int = 150) -> str:
    """Show the part of `text` that differs from `reference` (from the first difference on)."""
    if text == reference:
        return "(same)"
    ref, t = reference or "", text or ""
    prefix = 0
    limit = min(len(ref), len(t))
    while prefix < limit and ref[prefix] == t[prefix]:
        prefix += 1
    start = max(0, prefix - 30)
    snippet = t[start:start + width + 30]
    return ("…" if start else "") + _short(snippet, width)


def review_block(index: int, clusters: list[dict], full: bool = False, note: str | None = None) -> str:
    cluster = clusters[index - 1]
    members = cluster.get("members") or []
    venue = (cluster.get("venue") or {}).get("name", "?")
    names = sorted({m.get("name") for m in members if m.get("name")})
    lines = [f"REVIEW #{index}  {_short(cluster['name'], 100)} @ {_short(venue, 70)} — {cluster.get('day_of_week')}d "
             f"{cluster.get('local_start_time')} — {len(members)} events "
             f"{cluster.get('first_date')}..{cluster.get('last_date')}"]
    if note:
        lines.append(f"    note: {note}")
    if len(names) > 1:
        lines.append("    names: " + " | ".join(_short(n, 70) for n in names[:4]))
    descriptions = cluster.get("distinct_descriptions") or []
    if full:
        lines.extend(f"    d{number}: {description}" for number, description in enumerate(descriptions, 1))
    elif len(descriptions) > 1:
        reference = descriptions[0]
        shown = descriptions[:5]
        width = 150
        for n, desc in enumerate(shown, 1):
            if n == 1:
                tail = _differing_tail(descriptions[1], desc, width)
            else:
                tail = _differing_tail(reference, desc, width)
            lines.append(f"    d{n}:{tail}")
        if len(descriptions) > len(shown):
            lines.append(f"    (+{len(descriptions) - len(shown)} more distinct; --cluster {index})")
    if full:
        lines.append("    members: " + ", ".join(
            f"{m.get('ulid')} {_short(m.get('name'), 100)} ({m.get('start_date')}, {m.get('occurrence_count')}x)" for m in members))
    if note and len(members) >= 2:
        canonical = make_action("chosen-review", cluster_label(cluster), [index], members)["canonical"]
        lines.append(f"    if one series: apply --cluster {index} --dry-run   (canonical {canonical})")
    return "\n".join(lines)


def atomic_write_json(path: Path, data: dict) -> None:
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as output:
        staging = Path(output.name)
        try:
            json.dump(data, output, ensure_ascii=False, indent=1)
            output.close()
            staging.replace(path)
        finally:
            staging.unlink(missing_ok=True)


def plan_lock(plan_path: Path):
    """Exclusive lock shared by apply and plan regeneration for this state."""
    lock_path = plan_path.with_name(plan_path.name + ".lock")
    lock_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    handle = lock_path.open("a", encoding="utf-8")
    fcntl.flock(handle.fileno(), fcntl.LOCK_EX)
    return handle


def read_clusters(path: Path) -> list[dict]:
    return json.loads(path.read_text(encoding="utf-8"))["items"] or []


def cluster_at(index: int, clusters: list[dict]) -> dict:
    if not 1 <= index <= len(clusters):
        raise ValueError(f"cluster {index} is outside 1–{len(clusters)}")
    return clusters[index - 1]


def fingerprint(value) -> str:
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def node_fingerprint() -> str:
    return fingerprint(os.environ.get("TOGATHER_BASE_URL") or "http://localhost:8080")


def _cmd_series_locked(args: argparse.Namespace) -> None:
    if args.cluster is not None:
        clusters = read_clusters(args.json_file or STATE / "series.json")
        cluster_at(args.cluster, clusters)
        decision = classify(clusters)["flagged"].get(args.cluster)
        print(review_block(args.cluster, clusters, full=True, note=decision["note"] if decision else None))
        return

    if args.json_file:
        clusters = read_clusters(args.json_file)
    else:
        try:
            clusters = fetch_series(args.days, args.min_events)
        except subprocess.TimeoutExpired as error:
            raise RuntimeError("series scan timed out; rerun with a smaller --days window or try again") from error
        except RuntimeError as error:
            if re.search(r"\b504\b|gateway timeout|deadline exceeded|request timeout", str(error), re.I):
                raise RuntimeError("series scan timed out at the server; rerun with a smaller --days window or try again") from error
            raise
    result = classify(clusters)
    actions, reviews = result["actions"], result["review"]
    plan = {"generated_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
            "node": None if args.json_file else node_fingerprint(),
            "snapshot": fingerprint(clusters),
            "clusters": len(clusters), "actions": actions,
            "review": [{"cluster": idx, "name": clusters[idx - 1]["name"]} for idx in reviews]}
    STATE.mkdir(parents=True, exist_ok=True, mode=0o700)
    plan_path = STATE / "plan.json"
    atomic_write_json(STATE / "series.json", {"items": clusters})
    atomic_write_json(plan_path, plan)

    total_retire = sum(action["merged"] for action in actions)
    print(f"SERIES {len(clusters)} clusters -> {len(actions)} mechanical actions "
          f"({total_retire} events retired), {len(reviews)} clusters need a decision, "
          f"budget {args.budget}")
    if args.counts_only:
        return
    if actions:
        print(f"\nACTIONS (preview with: review_brief.py apply --budget {args.budget} --dry-run)")
        shown = actions[:args.show_actions] if args.show_actions else actions
        for action in shown:
            print(f" {action['rank']:>3} merged={action['merged']:>3} {action['kind']:<13} {_short(action['label'], 100)}")
        if len(actions) > len(shown):
            print(f" ({len(actions) - len(shown)} more actions in plan.json)")
    if reviews:
        print("\nNEEDS A DECISION")
        for idx in reviews:
            print(review_block(idx, clusters, note=result["flagged"][idx]["note"]))


def cmd_series(args: argparse.Namespace) -> None:
    # Keep scans and publication serialized with apply. Otherwise an older
    # scan started before an apply could replace its plan after the apply ends.
    if args.cluster is not None:
        _cmd_series_locked(args)
        return
    with plan_lock(STATE / "plan.json"):
        _cmd_series_locked(args)


# --------------------------------------------------------------------------- apply


def parse_indexes(value: str) -> list[int]:
    try:
        indexes = [int(index) for index in value.split(",")]
    except ValueError:
        raise argparse.ArgumentTypeError("expected comma-separated positive integers") from None
    if any(index < 1 for index in indexes) or len(set(indexes)) != len(indexes):
        raise argparse.ArgumentTypeError("expected distinct positive integers")
    return indexes


def selected_actions(args: argparse.Namespace, plan: dict, clusters: list[dict]) -> list[dict]:
    if args.cluster:
        if args.only or args.skip:
            raise ValueError("--cluster cannot be combined with --only or --skip")
        review = {entry["cluster"] for entry in plan["review"]}
        actions = []
        for index in sorted(args.cluster):
            cluster = cluster_at(index, clusters)
            if index not in review:
                raise ValueError(f"cluster {index} has no pending judgment in this plan")
            members = cluster.get("members") or []
            if len(members) < 2:
                raise ValueError(f"cluster {index} needs at least two members")
            action = make_action("chosen-review", cluster_label(cluster), [index], members)
            action["rank"] = f"c{index}"
            actions.append(action)
        return actions

    actions = sorted(plan["actions"], key=lambda action: action["rank"])
    known = {action["rank"] for action in actions}
    unknown = (set(args.only or []) | set(args.skip or [])) - known
    if unknown:
        raise ValueError(f"unknown action rank(s): {', '.join(map(str, sorted(unknown)))}")
    return [action for action in actions
            if (not args.only or action["rank"] in args.only) and action["rank"] not in (args.skip or [])]


def validate_action_members(actions: list[dict]) -> None:
    seen = set()
    for action in actions:
        ids = [action["canonical"], *action["retire"]]
        if len(ids) < 2 or any(not isinstance(ulid, str) or not ulid.isalnum() for ulid in ids):
            raise ValueError(f"invalid events in action {action['rank']}")
        if len(set(ids)) != len(ids) or seen.intersection(ids):
            raise ValueError(f"overlapping events in action {action['rank']}")
        seen.update(ids)


def action_identity(action: dict) -> str:
    """Stable identity shared by mechanical and manually chosen apply actions."""
    return fingerprint({"canonical": action["canonical"], "retire": sorted(action["retire"])})


def _cmd_apply_locked(args: argparse.Namespace, plan_path: Path) -> None:
    plan = json.loads(plan_path.read_text(encoding="utf-8"))
    if plan.get("node") is None and not args.dry_run:
        raise ValueError("run series against the target node to create an executable plan")
    if plan.get("node") is not None and plan["node"] != node_fingerprint():
        raise ValueError("plan targets a different TOGATHER_BASE_URL; rerun series")
    clusters = read_clusters(plan_path.with_name("series.json"))
    if plan.get("snapshot") != fingerprint(clusters):
        raise ValueError("plan and series snapshot differ; rerun series")
    actions = selected_actions(args, plan, clusters)
    validate_action_members(actions)

    # Persist plan-local action identities in the plan itself. An action is
    # claimed before the network call: after a crash/timeout its result may be
    # unknown, so it must not be replayed by a later apply invocation. A new
    # series scan creates a new plan and therefore a fresh checkpoint.
    checkpoint = plan.setdefault("apply_state", {})
    if not isinstance(checkpoint, dict):
        raise ValueError("invalid apply checkpoint in plan; rerun series")

    attempted = succeeded = done = failures = 0
    skipped_checkpoint = 0
    for action in actions:
        count = len(action["retire"])
        label = _short(action["label"], 90)
        identity = action_identity(action)
        if identity in checkpoint:
            skipped_checkpoint += 1
            print(f"SKIP rank {action['rank']} {label}: already {checkpoint[identity]} in this plan")
            continue
        if attempted + count > args.budget:
            print(f"BUDGET skip rank {action['rank']} ({label}); needs {count}, remaining {args.budget - attempted}")
            continue
        attempted += count
        command = ["review", "consolidate", action["canonical"], *action["retire"], "--transfer-occurrences"]
        if args.dry_run:
            command.append("--dry-run")
        if not args.dry_run:
            checkpoint[identity] = "in_flight (outcome may be unknown)"
            atomic_write_json(plan_path, plan)
        try:
            result = server_run(command, timeout=300)
        except ServerLaunchError:
            if not args.dry_run:
                del checkpoint[identity]
                atomic_write_json(plan_path, plan)
            raise
        except subprocess.TimeoutExpired:
            failures += 1
            if not args.dry_run:
                checkpoint[identity] = "uncertain after timeout"
                atomic_write_json(plan_path, plan)
            print(f"FAIL rank {action['rank']} {label}: server timed out")
            continue
        if result.returncode:
            failures += 1
            if not args.dry_run:
                # The CLI can fail while decoding a response after the server
                # committed, so any nonzero exit leaves the outcome uncertain.
                checkpoint[identity] = f"uncertain after exit {result.returncode}"
                atomic_write_json(plan_path, plan)
            detail = safe_server_detail(result.stderr)
            suffix = f": {detail}" if detail else ""
            print(f"FAIL rank {action['rank']} {label}: server exited {result.returncode}{suffix}")
            continue
        if not args.dry_run:
            checkpoint[identity] = "completed"
            atomic_write_json(plan_path, plan)
        done += 1
        succeeded += count
        tag = "DRY" if args.dry_run else "ok"
        print(f"{tag} {str(action['rank']):>4} {action['kind']:<13} merged={count:>3} {label}")
    outcome = "would_retire" if args.dry_run else "retired"
    print(f"\nSUMMARY actions={done} {outcome}={succeeded} "
          f"budget_left={args.budget - attempted} failed={failures} skipped_checkpoint={skipped_checkpoint}")
    if failures:
        raise SystemExit(1)


def cmd_apply(args: argparse.Namespace) -> None:
    plan_path = args.plan or STATE / "plan.json"
    with plan_lock(plan_path):
        _cmd_apply_locked(args, plan_path)


def resolve_repo(explicit: Path | None) -> Path:
    if explicit:
        return explicit.resolve()
    result = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True)
    if result.returncode:
        raise ValueError("run from the repo or pass --repo")
    return Path(result.stdout.strip())


def resolve_state(explicit: Path | None, repo: Path) -> Path:
    if explicit:
        return explicit.expanduser().resolve()
    if value := os.environ.get("TOGATHER_REVIEW_STATE"):
        return Path(value).expanduser().resolve()
    state_home = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local" / "state")
    repo_id = fingerprint(str(repo))[:12]
    return state_home / "togather-review" / repo_id


def nonnegative(value: str) -> int:
    parsed = int(value)
    if parsed < 0:
        raise argparse.ArgumentTypeError("expected a nonnegative integer")
    return parsed


def main() -> None:
    global REPO, STATE
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--repo", type=Path, help="repository containing the server binary")
    parser.add_argument("--state", type=Path, help="state directory (or TOGATHER_REVIEW_STATE)")
    modes = parser.add_subparsers(dest="mode", required=True)

    q = modes.add_parser("queue", help="pending queue summary with duplicate-match evidence")
    q.set_defaults(func=cmd_queue)

    s = modes.add_parser("series", help="classify weekly-series clusters and write plan.json")
    s.add_argument("--days", type=int, default=90)
    s.add_argument("--min-events", type=int, default=3, help="cluster size floor (2 hunts stray occurrences)")
    s.add_argument("--budget", type=nonnegative, default=60, help="consolidation budget used in printed commands")
    s.add_argument("--show-actions", type=nonnegative, default=60, help="how many action lines to print (0=all)")
    s.add_argument("--counts-only", action="store_true")
    s.add_argument("--json-file", type=Path, help="read a saved series JSON instead of calling the server")
    s.add_argument("--cluster", type=int, help="print full evidence for one cluster and exit")
    s.set_defaults(func=cmd_series)

    a = modes.add_parser("apply", help="execute plan.json consolidations within budget")
    a.add_argument("--plan", type=Path, help="path to plan.json (default state dir)")
    a.add_argument("--budget", type=nonnegative, default=60)
    a.add_argument("--dry-run", action="store_true")
    a.add_argument("--only", type=parse_indexes, help="comma-separated action ranks")
    a.add_argument("--skip", type=parse_indexes, help="comma-separated action ranks to leave out")
    a.add_argument("--cluster", type=parse_indexes, help="comma-separated REVIEW cluster numbers to consolidate as one-series")
    a.set_defaults(func=cmd_apply)

    args = parser.parse_args()
    try:
        REPO = resolve_repo(args.repo)
        STATE = resolve_state(args.state, REPO)
        args.func(args)
    except json.JSONDecodeError:
        sys.exit("review_brief: invalid JSON from the server or saved state")
    except (KeyError, TypeError):
        sys.exit("review_brief: unexpected data shape from the server or saved state")
    except (OSError, ValueError, RuntimeError, subprocess.TimeoutExpired) as error:
        sys.exit(f"review_brief: {error}")


if __name__ == "__main__":
    main()
