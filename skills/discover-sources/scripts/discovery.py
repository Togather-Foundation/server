"""Manage a local discovery checkpoint and render portable scraper drafts."""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from datetime import date
from pathlib import Path
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit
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
    args = parser.parse_args()

    try:
        if args.mode == "record":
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
