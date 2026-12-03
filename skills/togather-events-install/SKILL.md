---
name: togather-events-install
description: Set up automated daily event curation from your city's Togather SEL instance — poll change feed, curate against your preferences, deliver to your messaging platform. Use when your city has a Togather server and you want daily event picks delivered to Telegram, Matrix, Discord, or any Hermes-supported platform.
license: MIT
metadata:
  author: togather-foundation
  version: "1.1"
  hermes:
    tags: [togather, events, curation, cron, discovery]
    category: productivity
    related_skills: [togather-events-search]
---
<!-- AGENT:NAV
purpose:~togather;hermes;event;city;events;cron;key;node
lines:49
-->

# Install Togather event curation

Requires Hermes cron, terminal and file tools, Python 3.9+, and a Togather node.

1. Confirm the node URL, configured city, and delivery destination. Use the
   operator's node URL. Poll the public change feed anonymously. If the
   operator requires a key, add `--api-key "$TOGATHER_API_KEY"` to the
   commands for that node, with the key supplied at runtime.
2. Copy the poller from this skill and test it. A zero event count is valid.
   On failure, inspect the status and error. The poller retries a page
   twice when its `429` gives a `Retry-After` of at most 60 seconds.

   ```bash
   mkdir -p ~/.hermes/scripts ~/.hermes/togather
   cp "$SKILL_DIR/scripts/togather-poll.py" ~/.hermes/scripts/
   python3 ~/.hermes/scripts/togather-poll.py --server "$SERVER" --city "$CITY"
   ```

3. Create `~/.hermes/togather/event-profile.md` from the bundled
   [profile template](assets/event-profile-template.md). Offer the template
   as-is or ask about recent favorites, missed events, venues, interests,
   people to watch, things to skip, and practical constraints. Record the
   user's preferences and show them the editable file.
4. Read the [cron prompts](references/cron-prompts.md) when creating the
   daily and weekly jobs. Copy the resolved instructions into the jobs so
   they work independently of this conversation.
5. Verify both jobs are enabled and the profile exists. Confirm the
   schedule and destination. Run a delivery test only if requested.
   Offer `togather-events-search` for ad-hoc searches.

`SKILL_DIR` is the directory containing this file. The poller uses a coarse
venue-name blacklist. Use event addresses for precise neighborhood selection.
