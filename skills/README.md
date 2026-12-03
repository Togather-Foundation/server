<!-- AGENT:NAV
purpose:~togather;skills;install;server;hermes;events;source;event
lines:98
nav[16]{s,n,name,about}:
23,76,#Agent Skills for Togather SEL,~togather;skills;install;server;hermes
30,15,##For Contributors,~source;maintain;release;agentmap;configure
32,5,###,~source;configure;analysis;configuration;delegate
37,4,###,~release;deploy;prepare;publish;sel
41,4,###,~maintain;agentmap;files;long;markdown
45,10,##For City Residents,~togather;events;city;event;search
49,3,###,~event;togather;daily;events;install
52,3,###,~events;search;togather;api;city
55,10,##For Server Operators,~server;togather;reference;review;data
59,3,###,~review;togather;batch;cli;data
62,3,###,~server;ops;reference;togather;api
65,25,##Install,~install;skills;togather;hermes;events
67,19,###Hermes,~togather;install;hermes;skills;events
86,4,###Other Agents,~skill;agent;directory;skills;specification
90,6,##Prerequisites,~access;admin;anonymously;api;authenticated
96,3,##Format,~skills;specification;agent;agentskills;assets
-->

# Agent Skills for Togather SEL

[Agent Skills](https://agentskills.io) for Togather SEL. This directory is the canonical
source for workflows shared by Hermes, Claude Code, Codex, OpenCode, and other compatible
harnesses. Harness-specific discovery directories symlink here; do not copy skill content
into an adapter directory.

## For Contributors

### [configure-source](configure-source/)

Inspect one or more live event sites, delegate source analysis, validate extraction, and
write scraper source configuration.

### [release](release/)

Validate, prepare, publish, and deploy a Togather SEL Server release.

### [agentmap-maintain](agentmap-maintain/)

Read and maintain navigation metadata in long Markdown files.

## For City Residents

If your city has a Togather server (ask your local volunteer operator):

### [togather-events-install](togather-events-install/)
Setup wizard for automated daily event curation. Installs a polling script, creates cron jobs for daily picks and weekly digests, and walks you through configuring your event profile. The fastest path from "my city has Togather" to "I get event recommendations in my chat."

### [togather-events-search](togather-events-search/)
Ad-hoc event queries via the public API. Domain, keyword, city, and date filters. For when you want to search events without the full curation pipeline.

## For Server Operators

If you run a Togather SEL instance:

### [togather-review](togather-review/)
Guidebook for triaging the event review queue. Warning types, batch strategies, source patterns, and CLI reference. For server operators doing data janitor work.

### [togather-server-ops](togather-server-ops/)
Authentication, REST API reference, MCP connectivity, and data quality patterns. The operator's reference manual for the server's interfaces.

## Install

### Hermes

Add this repo as a skill source, then install individual skills:

```bash
hermes skills tap add Togather-Foundation/server
hermes skills install togather-events-install
hermes skills install togather-events-search
hermes skills install togather-review
hermes skills install togather-server-ops
```

Or install them all:

```bash
hermes skills tap add Togather-Foundation/server
hermes skills install togather-events-install togather-events-search togather-review togather-server-ops
```

### Other Agents

Copy the skill directory you want into your agent's skills folder. Each skill is a self-contained directory with a `SKILL.md` file following the [Agent Skills specification](https://agentskills.io/specification).

## Prerequisites

- A running Togather SEL server
- API keys for authenticated operations, including admin scope for review queue access. Public queries can run anonymously.
- For the curation pipeline: Hermes with cron scheduling, Python 3.9+, curl

## Format

All skills follow the [Agent Skills v1 specification](https://agentskills.io/specification). Each is a directory containing a `SKILL.md` with YAML frontmatter (name, description, license, compatibility, metadata) and Markdown body. Optional `scripts/`, `references/`, and `assets/` directories as needed.
