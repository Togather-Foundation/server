"""Manage a local discovery checkpoint and render portable scraper drafts."""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from collections import Counter
from datetime import date
from http.client import HTTPException
from pathlib import Path
from urllib.parse import parse_qsl, quote, urlencode, urlsplit, urlunsplit
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

import yaml


STATUSES = ("candidate", "validated", "seasonal", "blocked", "dismissed")
RECIPES = ("ics", "wordpress-tribe", "wordpress-mec", "tockify", "bibliocommons")
DOMAINS = ("arts", "music", "culture", "sports", "community", "education", "general")


def public_url(url):
    if not isinstance(url, str) or any(character.isspace() for character in url):
        raise ValueError("expected an HTTP(S) URL without whitespace")
    parsed = urlsplit(url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname or parsed.username is not None:
        raise ValueError("expected an HTTP(S) URL without credentials")
    return parsed


def feed_key(url):
    parsed = public_url(url)
    return urlunsplit((parsed.scheme, parsed.netloc, parsed.path.rstrip("/"), "", ""))


def read_state(path):
    if not path.exists():
        return {"searched": [], "candidates": {}, "repairs": {}}
    with path.open(encoding="utf-8") as source:
        return json.load(source)


def distinct_text(values):
    if not isinstance(values, list) or any(not isinstance(item, str) or not item.strip() for item in values):
        raise ValueError("expected a list of non-empty strings")
    return list(dict.fromkeys(values))


def record_batch(path, batch):
    if not isinstance(batch, dict):
        raise ValueError("expected a JSON object")
    unknown = batch.keys() - {"searched", "candidates", "repairs"}
    if unknown:
        raise ValueError(f"unknown batch keys: {', '.join(sorted(unknown))}")
    for key, values in batch.items():
        if not isinstance(values, list):
            raise ValueError(f"expected a list for {key}")

    state = read_state(path)
    state["searched"] = distinct_text(state["searched"] + distinct_text(batch.get("searched", [])))
    for item in batch.get("candidates", []):
        key = feed_key(item["url"])
        previous = state["candidates"].get(key, {})
        candidate = previous | item
        candidate["evidence"] = distinct_text(
            previous.get("evidence", []) + distinct_text(item.get("evidence", []))
        )
        # A rediscovery must preserve the validated fetch URL, including its query.
        if previous.get("status") == "validated" and "status" not in item:
            candidate["url"] = previous["url"]
        status = candidate.setdefault("status", "candidate")
        if status not in STATUSES:
            raise ValueError(f"unknown candidate status: {status}")
        if "revisit" in item:
            date.fromisoformat(item["revisit"])
        if status == "seasonal" and not candidate.get("revisit"):
            raise ValueError("seasonal candidates need a revisit date")
        priority = candidate.get("priority", 0)
        if type(priority) is not int or not 0 <= priority <= 3:
            raise ValueError("candidate priority must be an integer from 0 to 3")
        state["candidates"][key] = candidate

    repairs = state.setdefault("repairs", {})
    for repair in batch.get("repairs", []):
        name = repair["name"]
        if not isinstance(name, str) or not name.strip():
            raise ValueError("repair needs the existing config name")
        if repair["status"] not in ("drafted", "deferred", "verified"):
            raise ValueError(f"unknown repair status: {repair['status']}")
        if repair.get("revisit"):
            date.fromisoformat(repair["revisit"])
        repairs[name] = repair

    # One run owns a ledger. Write in the same directory so an interrupted batch
    # leaves the prior checkpoint readable.
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, mode="w", encoding="utf-8", delete=False) as target:
        temporary = Path(target.name)
        try:
            json.dump(state, target, ensure_ascii=False, indent=2)
            target.write("\n")
            target.close()
            temporary.replace(path)
        finally:
            temporary.unlink(missing_ok=True)


def inventory(directories):
    known = {}
    for directory in directories:
        if not directory.is_dir():
            raise ValueError(f"inventory directory does not exist: {directory}")
        for path in sorted(directory.glob("*.yaml")):
            if path.name.startswith("_"):
                continue
            config = yaml.safe_load(path.read_text(encoding="utf-8"))
            sitemap = config.get("sitemap") or {}
            urls = [config.get("url"), sitemap.get("url"), *(config.get("urls") or [])]
            for url in filter(None, urls):
                key = feed_key(url)
                known[key] = known.get(key, False) or config.get("enabled", True)
    return known


def node_inventory(path):
    payload = json.loads(path.read_text(encoding="utf-8"))
    known = {}
    repairs = []
    for source in payload["items"]:
        if source["url"]:
            key = feed_key(source["url"])
            known[key] = known.get(key, False) or source["enabled"]
        if source["enabled"] and (
            source.get("last_run_status") in ("failed", "partial")
            or source.get("last_run_events_failed", 0) > 0
        ):
            repairs.append({
                "name": source["name"],
                "url": source["url"],
                "status": source.get("last_run_status"),
                "events_failed": source.get("last_run_events_failed", 0),
                "last_run_started_at": source.get("last_run_started_at"),
                "evidence": {
                    "url": source["url"],
                    "status": source.get("last_run_status"),
                    "error": source.get("last_run_error_message"),
                    "events_failed": source.get("last_run_events_failed", 0),
                },
            })
    return known, sorted(repairs, key=lambda row: (
        row["status"] != "failed", -row["events_failed"], row["name"]
    ))


def repair_queue(repairs, history, today):
    queue = []
    pending = []
    for repair in repairs:
        previous = history.get(repair["name"])
        row = {**repair, "disposition": "investigate"}
        if previous:
            row["previous"] = previous
        if previous and previous["status"] in ("drafted", "deferred"):
            revisit = previous.get("revisit")
            if "evidence" in previous:
                changed = previous["evidence"] != repair["evidence"]
            else:
                # Older ledgers recorded only the run timestamp.
                changed = previous.get("last_run_started_at") != repair["last_run_started_at"]
            if changed:
                row["disposition"] = "changed"
            elif revisit and date.fromisoformat(revisit) <= today:
                row["disposition"] = "revisit_due"
            else:
                row["disposition"] = "pending"
                pending.append(row)
                continue
        queue.append(row)
    return queue, pending


def classify(candidate, known, today):
    key = feed_key(candidate["url"])
    status = candidate.get("status", "candidate")
    if key in known:
        return "configured" if known[key] else "repair"
    revisit = candidate.get("revisit")
    if status in ("seasonal", "blocked") and revisit and date.fromisoformat(revisit) <= today:
        return "revisit_due"
    return status


def recipe(platform, target, name, domain, timezone, max_pages):
    if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", name):
        raise ValueError("name must be a lowercase hyphenated slug")
    try:
        ZoneInfo(timezone)
    except ZoneInfoNotFoundError as error:
        raise ValueError(f"unknown IANA timezone: {timezone}") from error
    if max_pages is not None and platform != "bibliocommons":
        raise ValueError("--max-pages applies to bibliocommons")
    url = target
    method = "ics"
    if platform == "tockify":
        if not re.fullmatch(r"[A-Za-z0-9_-]+", target):
            raise ValueError("expected the Tockify calendar name from the embed")
        url = f"https://tockify.com/api/feeds/ics/{target}"
    elif platform == "bibliocommons":
        parsed = public_url(target)
        match = re.fullmatch(r"([a-z0-9-]+)\.bibliocommons\.com", parsed.hostname)
        if not match or parsed.path.rstrip("/") != "/v2/events":
            raise ValueError("expected the library's BiblioCommons /v2/events listing URL")
        if max_pages is None or max_pages < 1:
            raise ValueError("bibliocommons needs a positive --max-pages")
        url = f"https://gateway.bibliocommons.com/v2/libraries/{match[1]}/rss/events"
        method = "bibliocommons_rss"
    else:
        parsed = public_url(target)
        parameter = {"wordpress-tribe": "ical", "wordpress-mec": "mec-ical-feed"}.get(platform)
        if parameter:
            pairs = [(key, value) for key, value in parse_qsl(parsed.query, keep_blank_values=True)
                     if key != parameter]
            pairs.append((parameter, "1"))
            parsed = parsed._replace(query=urlencode(pairs))
        url = parsed._replace(fragment="").geturl()
    config = {
        "name": name, "url": url, "extraction_method": method, "domain": domain,
        "timezone": timezone, "schedule": "daily", "enabled": False,
    }
    if max_pages is not None:
        config["max_pages"] = max_pages
    return config


def validate(server, draft, limit):
    binary = shutil.which(server)
    if binary is None:
        raise ValueError(f"server executable not found: {server}")
    command = [str(Path(binary).resolve()), "scrape", "source", "--source-file",
               str(draft.resolve(strict=True)), "--dry-run", "--verbose"]
    if limit is not None:
        if limit < 1:
            raise ValueError("--limit must be positive")
        command.extend(["--limit", str(limit)])
    # The CLI can track dry runs in a database and load dotenv from its cwd
    # or ENV_FILE. Keep this invocation independent of the monitored node.
    environment = os.environ.copy()
    environment.pop("DATABASE_URL", None)
    environment.pop("ENV_FILE", None)
    environment["ENVIRONMENT"] = "development"
    with tempfile.TemporaryDirectory(prefix="togather-source-dry-run-") as workspace:
        return subprocess.run(command, cwd=workspace, env=environment, check=False).returncode


def _short(value, limit):
    text = " ".join(str(value).split())
    return text if len(text) <= limit else text[: limit - 1].rstrip() + "…"


def failure_clusters(failures):
    """Group event failures by error class so a ticket carries one line per class."""
    clusters = {}
    for item in failures or []:
        if not isinstance(item, dict):
            continue
        raw = " ".join(str(item.get("message") or "(no message)").split())
        # Omit long lists of allowed values; the offending value is in the head.
        head = raw.partition("; allowed:")[0]
        message = _short(head, 240)
        class_key = re.sub(r'"[^"]*"|https?://\S+|[0-9]+', "<v>", head)
        row = clusters.setdefault(class_key, {"count": 0, "message": message, "url": item.get("url")})
        row["count"] += 1
    return sorted(clusters.values(), key=lambda row: -row["count"])


def diagnostics_brief(path, name=None):
    payload = json.loads(path.read_text(encoding="utf-8"))
    latest = payload.get("latest_run") or {}
    recent = (payload.get("recent_runs") or [])[:10]
    statuses = Counter(run["status"] for run in recent if run.get("status"))
    clean = next((run for run in recent
                  if run.get("status") == "completed" and not int(run.get("events_failed") or 0)), None)
    last_success = payload.get("last_successful_run") or {}
    return {
        "name": name or payload.get("source_name") or latest.get("source_name"),
        "latest": {
            "started_at": latest.get("started_at"),
            "status": latest.get("status"),
            "events_found": latest.get("events_found"),
            "events_new": latest.get("events_new"),
            "events_dup": latest.get("events_dup"),
            "events_failed": latest.get("events_failed"),
            "error_message": latest.get("error_message"),
            "quality_warnings": latest.get("quality_warnings"),
            "failures": failure_clusters(latest.get("event_failures")),
            "total_failures": len(latest.get("event_failures") or []),
        },
        "recent_runs": len(recent),
        "recent_status": statuses,
        "last_clean_started_at": clean.get("started_at") if clean else None,
        "last_success_started_at": last_success.get("started_at"),
    }


def config_digest(path):
    config = yaml.safe_load(path.read_text(encoding="utf-8")) or {}
    if not isinstance(config, dict):
        raise ValueError("expected a YAML mapping")
    bits = []

    def add(key, value, limit=160):
        if value is None:
            return
        if isinstance(value, bool):
            value = "true" if value else "false"
        bits.append(f"{key}={_short(value, limit)}")

    for key in ("enabled", "tier", "extraction_method", "schedule", "max_pages"):
        if key in config:
            add(key, config[key], 40)
    url = config.get("url") or (config.get("sitemap") or {}).get("url")
    if isinstance(url, str):
        parsed = urlsplit(url)
        add("url", urlunsplit((parsed.scheme, parsed.netloc.rsplit("@", 1)[-1], parsed.path, "", "")), 140)
    if config.get("urls"):
        add("urls", len(config["urls"]), 10)
    selectors = config.get("selectors")
    if isinstance(selectors, dict) and selectors:
        add("selectors", ",".join(sorted(selectors)), 220)
    for key in ("suppress_review_warnings", "request_timeout_seconds", "default_location"):
        if key in config:
            add(key, config[key] if not isinstance(config[key], dict) else json.dumps(config[key], ensure_ascii=False), 160)
    return bits


class NoRedirect(HTTPRedirectHandler):
    """Keep node credentials on the origin selected by the operator."""

    def redirect_request(self, request, response, code, message, headers, newurl):
        return None


def admin_session(base, key):
    parsed = public_url(base)
    if parsed.query or parsed.fragment:
        raise ValueError("TOGATHER_BASE_URL cannot contain a query or fragment")
    opener = build_opener(NoRedirect)
    request = Request(
        f"{base.rstrip('/')}/api/v1/auth/token", method="POST",
        headers={"Authorization": f"Bearer {key}", "Accept": "application/json"},
    )
    with opener.open(request, timeout=30) as response:
        payload = json.load(response)
    token = payload.get("token") if isinstance(payload, dict) else None
    if not isinstance(token, str) or not token.strip():
        raise ValueError("node did not return an admin token")
    return opener, token


def fetch_diagnostics(opener, base, token, name, destination):
    url = f"{base.rstrip('/')}/api/v1/admin/scraper/sources/{quote(name, safe='')}/diagnostics"
    request = Request(url, headers={"Authorization": f"Bearer {token}", "Accept": "application/json"})
    with opener.open(request, timeout=60) as response:
        payload = json.load(response)
    if (
        not isinstance(payload, dict) or payload.get("source_name") != name
        or "latest_run" not in payload
        or (payload["latest_run"] is not None and not isinstance(payload["latest_run"], dict))
        or not isinstance(payload.get("recent_runs"), list)
    ):
        raise ValueError("unexpected diagnostics response")
    # Publish only complete responses and keep diagnostics private.
    with tempfile.NamedTemporaryFile(dir=destination.parent, mode="w", encoding="utf-8", delete=False) as target:
        temporary = Path(target.name)
        try:
            json.dump(payload, target)
            target.close()
            temporary.replace(destination)
        finally:
            temporary.unlink(missing_ok=True)


def load_board(path):
    data = json.loads(path.read_text(encoding="utf-8"))
    if isinstance(data, dict):
        data = next((data[key] for key in ("tickets", "tasks", "items") if key in data), None)
    if not isinstance(data, list) or any(not isinstance(task, dict) for task in data):
        raise ValueError("expected a list of tickets or an object containing tickets, tasks or items")
    return data


def matching_tickets(board, name, limit=4):
    # Accept the exact slug or the same words in order as a title phrase.
    title_hint = re.escape(name).replace(r"\-", r"[ -]+")
    title_pattern = re.compile(rf"(?<![\w-]){title_hint}(?![\w-])", re.IGNORECASE)
    path_pattern = re.compile(rf"configs/sources/{re.escape(name)}(?:\.ya?ml)?(?![\w/-]|\.[\w.])", re.IGNORECASE)
    hits = []
    for task in board:
        if task.get("status") in ("done", "archived", "closed"):
            continue
        title = task.get("title") or ""
        body = task.get("body") or ""
        if title_pattern.search(title) or path_pattern.search(body):
            hits.append({"id": task.get("id"), "status": task.get("status"), "title": _short(title, 110)})
            if len(hits) == limit:
                break
    return hits


def fetch_error(error):
    if isinstance(error, HTTPError):
        return f"HTTP {error.code}"
    if isinstance(error, (URLError, TimeoutError, HTTPException)):
        return "node request failed or timed out"
    if isinstance(error, OSError):
        return "could not save diagnostics"
    return "unexpected node response"


def brief(args):
    report = json.loads(args.report.read_text(encoding="utf-8"))
    queue = report.get("repairs") or []
    pending = report.get("pending_repairs") or []
    if args.count < 0:
        raise ValueError("--count must be non-negative")
    selected = queue[:args.count] if args.count else queue

    board = None
    board_status = "not checked (pass --board-json with an open-ticket export)"
    if args.board_json:
        try:
            board = load_board(args.board_json)
        except (OSError, ValueError) as error:
            board_status = f"unavailable ({_short(error, 180)})"

    base = os.environ.get("TOGATHER_BASE_URL")
    key = os.environ.get("TOGATHER_ADMIN_API_KEY")
    if args.fetch and not (base and key):
        raise ValueError("--fetch needs TOGATHER_BASE_URL and TOGATHER_ADMIN_API_KEY in the environment")

    lines = [f"QUEUE {len(queue)} to investigate · {len(pending)} pending (unchanged) · showing {len(selected)}"]
    if board is None and not args.no_tickets:
        lines.append(f"tickets: {board_status}")

    opener = None
    if args.fetch and selected:
        try:
            args.diagnostics_dir.mkdir(parents=True, exist_ok=True)
            opener, token = admin_session(base, key)
        except (OSError, ValueError, HTTPException) as error:
            lines.append(f"diagnostics fetch unavailable ({fetch_error(error)}); using saved files if present")

    for index, row in enumerate(selected, 1):
        name = row["name"]
        if name in (".", "..") or not re.fullmatch(r"[\w.-]+", name):
            raise ValueError("report contains an invalid source name")
        header = f"\n{index}. {_short(name, 100)} — {row.get('status')}, {row.get('events_failed', 0)} failed [{row.get('disposition')}]"
        lines.append(header)
        diag_path = args.diagnostics_dir / f"{name}.diagnostics.json"
        diag_error = None
        if opener is not None:
            try:
                fetch_diagnostics(opener, base, token, name, diag_path)
            except (OSError, ValueError, HTTPException) as error:
                diag_error = fetch_error(error)
                if diag_path.exists():
                    lines.append(f"   diagnostics fetch failed ({diag_error}); using saved file")
        diag = None
        if diag_path.exists():
            try:
                diag = diagnostics_brief(diag_path, name)
            except (OSError, ValueError, TypeError, AttributeError):
                diag_error = "unreadable saved diagnostics"
        if diag and diag["latest"]["status"]:
            latest = diag["latest"]
            if row.get("last_run_started_at") and latest["started_at"] != row["last_run_started_at"]:
                lines.append("   diagnostics run differs from the inventory run")
            counts = " ".join(f"{k}={latest.get(k)}" for k in ("events_found", "events_new", "events_dup", "events_failed"))
            lines.append(f"   run {latest.get('started_at')} {latest.get('status')}: {counts}")
            if latest.get("error_message"):
                lines.append(f"   run error: {_short(latest['error_message'], 200)}")
            for cluster in latest["failures"][:4]:
                lines.append(f"   fail {cluster['count']}x: {cluster['message']} (e.g. {_short(cluster['url'], 110)})")
            if latest["total_failures"] > sum(c["count"] for c in latest["failures"][:4]):
                lines.append(f"   (+{latest['total_failures'] - sum(c['count'] for c in latest['failures'][:4])} more failures)")
            if latest.get("quality_warnings"):
                lines.append(f"   warnings: {_short(latest['quality_warnings'], 220)}")
            status_text = ",".join(f"{k}:{v}" for k, v in diag["recent_status"].items())
            history = f"   history {diag['recent_runs']} runs [{_short(status_text, 120)}]"
            if diag["last_clean_started_at"]:
                history += f" · last clean {diag['last_clean_started_at']}"
            elif diag["last_success_started_at"]:
                history += f" · last completed {diag['last_success_started_at']}"
            else:
                history += " · no clean run in these"
            lines.append(history)
        else:
            reason = diag_error or ("no recorded runs" if diag else "no saved file")
            lines.append(f"   diagnostics: none ({reason})")
            inventory_error = (row.get("evidence") or {}).get("error")
            if inventory_error:
                lines.append(f"   inventory run error: {_short(inventory_error, 200)}")
        config_path = args.configs / f"{name}.yaml"
        if config_path.exists():
            try:
                bits = config_digest(config_path)
                lines.append(f"   config {name}.yaml: " + " ".join(bits))
            except (OSError, ValueError, AttributeError, yaml.YAMLError):
                lines.append(f"   config {name}.yaml: unreadable")
        else:
            lines.append(f"   config: no snapshot YAML for {name}")
        previous = row.get("previous")
        if previous:
            note = previous.get("notes") or ""
            revisit = previous.get("revisit")
            lines.append(f"   ledger {previous.get('status')}"
                         + (f" revisit {revisit}" if revisit else "")
                         + (f" — {_short(note, 320)}" if note else ""))
        if board is not None:
            tickets = matching_tickets(board, name)
            lines.append("   tickets: " + ("; ".join(f"{t['id']} {t['status']} {t['title']}" for t in tickets) if tickets else "none matching"))
    remaining = len(queue) - len(selected)
    if remaining:
        lines.append(f"\n{remaining} queued source(s) outside this brief")
    print("\n".join(lines))
    if args.json:
        print(json.dumps({"queue": [row["name"] for row in queue], "pending": len(pending),
                          "shown": [row["name"] for row in selected], "tickets_available": board is not None}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    record = modes.add_parser("record", help="merge a completed batch in JSON from stdin")
    record.add_argument("ledger", type=Path)
    report = modes.add_parser("report", help="print the ledger with current inventory matches")
    report.add_argument("ledger", type=Path)
    report.add_argument("--inventory", type=Path, action="append", default=[])
    report.add_argument("--node-inventory", type=Path, help="JSON from the node's admin scraper source list")
    render = modes.add_parser("recipe", help="print a disabled scraper YAML draft")
    render.add_argument("platform", choices=RECIPES)
    render.add_argument("target", help="calendar URL, or calendar name for Tockify")
    render.add_argument("--name", required=True)
    render.add_argument("--domain", required=True, choices=DOMAINS)
    render.add_argument("--timezone", required=True)
    render.add_argument("--max-pages", type=int)
    dry_run = modes.add_parser("validate", help="run the scraper without attaching to a node database")
    dry_run.add_argument("draft", type=Path)
    dry_run.add_argument("--server", default="./server", help="path to the local server executable")
    dry_run.add_argument("--limit", type=int, help="cap the dry-run sample size")
    brief_mode = modes.add_parser(
        "brief", help="print a compact per-source evidence sheet for the queued repairs"
    )
    brief_mode.add_argument("report", type=Path, help="report.json from the report subcommand")
    brief_mode.add_argument("--configs", type=Path, required=True,
                            help="directory containing the target node's source YAML snapshot")
    brief_mode.add_argument("--diagnostics-dir", type=Path, required=True,
                            help="where <name>.diagnostics.json files live; fetched here with --fetch")
    brief_mode.add_argument("--count", type=int, default=5, help="how many queued sources to show (0 = all)")
    brief_mode.add_argument("--fetch", action="store_true",
                            help="fetch each shown source's diagnostics from the node (needs TOGATHER_BASE_URL, TOGATHER_ADMIN_API_KEY)")
    tickets = brief_mode.add_mutually_exclusive_group()
    tickets.add_argument("--board-json", type=Path, help="read open tickets from a local JSON export")
    tickets.add_argument("--no-tickets", action="store_true", help="skip ticket matching")
    brief_mode.add_argument("--json", action="store_true", help="append one-line JSON summary")
    args = parser.parse_args()

    try:
        if args.mode == "brief":
            brief(args)
        elif args.mode == "record":
            record_batch(args.ledger, json.load(sys.stdin))
        elif args.mode == "report":
            state = read_state(args.ledger)
            known = inventory(args.inventory)
            repairs = []
            if args.node_inventory:
                live, repairs = node_inventory(args.node_inventory)
                known.update(live)
            repair_history = state.get("repairs", {})
            today = date.today()
            repairs, pending_repairs = repair_queue(repairs, repair_history, today)
            candidates = sorted(state["candidates"].values(),
                                key=lambda row: (-row.get("priority", 0), row["url"]))
            for candidate in candidates:
                candidate["disposition"] = classify(candidate, known, today)
            print(json.dumps({
                "searched": state["searched"], "repairs": repairs, "candidates": candidates,
                "pending_repairs": pending_repairs, "repair_history": list(repair_history.values()),
            }, indent=2))
        elif args.mode == "validate":
            return validate(args.server, args.draft, args.limit)
        else:
            config = recipe(args.platform, args.target, args.name, args.domain, args.timezone, args.max_pages)
            print(yaml.safe_dump(config, sort_keys=False), end="")
    except (OSError, ValueError, KeyError, TypeError, AttributeError, yaml.YAMLError) as error:
        parser.exit(1, f"discovery: {error}\n")


if __name__ == "__main__":
    sys.exit(main())
