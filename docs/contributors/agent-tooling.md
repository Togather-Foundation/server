<!-- AGENT:NAV
purpose:codex;agents;repository;mcp;configuration;skills;configure;files
lines:116
nav[6]{s,n,name,about}:
13,104,#Agent Tooling,~codex;agents;mcp;skills;skill
20,15,##Codex setup,~codex;mcp;togather;hermes;api
35,16,##Shared instructions,~skill;skills;agents;configure;discover
51,22,##Custom agents,~agents;docs;reviewer;change;codex
73,27,##MCP configuration boundary,~codex;mcp;configuration;hermes;user
100,17,##Verification,~codex;configuration;mcp;pathlib;toml
-->

# Agent Tooling

Togather supports both Codex and OpenCode from one repository-owned set of instructions.
Repository policy lives in `AGENTS.md`, reusable workflows live in `skills/`, and custom
role prompts live in `agents/agents/`. Small harness adapters expose those canonical files
to each client.

## Codex setup

1. Open the repository in Codex and mark it as trusted. Codex only loads project-scoped
   `.codex/config.toml`, custom agents, hooks, and rules for trusted projects.
2. Use the shared instructions, skills and role adapters below. Configure only the
   optional services your workflow needs; contributing does not require Hermes,
   a personal board or access to a hosted Togather instance.
3. Export credentials for the optional MCP connections you use before starting
   the client. Hermes uses `KANBAN_MCP_API_KEY` and Togather uses
   `TOGATHER_MCP_API_KEY`. Keep credentials in the environment or secret manager.
   Configure your own board and review routing in your local setup.
4. Inspect available connections with `codex mcp list`. The checked-in configuration
   declares `context7` for external library docs and `togather` for the configured
   SEL instance. Add Hermes separately if you use it for task tracking.

## Shared instructions

| Purpose | Canonical source | Codex adapter | OpenCode adapter |
|---|---|---|---|
| Repository policy | `AGENTS.md` and nested `AGENTS.md` files | Native discovery | Native discovery |
| Reusable skills | `skills/<name>/SKILL.md` | `.codex/skills/<name>` symlink | Native skill or command symlink |
| Configure a scraper | `skills/configure-source/SKILL.md` | `$configure-source` | `/configure-source` |
| Discover or repair sources | [Discovery skill](../../skills/discover-sources/SKILL.md) | `$discover-sources` | `/discover-sources` |
| Cut a release | `skills/release/SKILL.md` | `$release` | `/release` |
| Wait for reviews and land approved work | [Landing skill](../../skills/land-reviewed-work/SKILL.md) | `$land-reviewed-work` | Load the canonical skill |
| Specialized roles | `agents/agents/*.md` | Thin custom-agent wrappers | Symlinked native agent definitions |

The adapter files contain only client-specific schema. Workflow prose is not copied,
so edits happen in one place. Codex follows symlinked skill directories, while OpenCode
command files point at the same `SKILL.md` files.

## Custom agents

Codex project agents are defined in `.codex/agents/`:

- `explore` performs read-only codebase discovery.
- `diagnose` investigates hard failures without editing files.
- `scraper-worker` owns one live scraper-source inspection and YAML update.
- `docs-reviewer` compares a change with user docs, operator runbooks, and skills,
  including files the change did not edit. Use it before handing off a
  user- or operator-visible change. Pass the base/head or working diff.

Ask Codex to delegate to one of these agents by name. The wrapper tells the subagent to
load the canonical prompt in `agents/agents/`, avoiding a second copy of the role.
When custom agents are unavailable, use the
[docs review checklist](../../agents/agents/docs-reviewer.md) directly.

`make lint-docs` runs locally and in GitHub CI. It checks repository file links
from Markdown, including skills and role prompts, and documented public REST
query names, including both quickstart formats. The [reviewer](../../agents/agents/docs-reviewer.md)
compares prose and examples with the implementation for semantic changes such as
authentication, response fields, and rollout order.

## MCP configuration boundary

Register your Hermes endpoint in the Codex user configuration
(`~/.codex/config.toml` by default). Set `HERMES_MCP_URL` to your endpoint before
running this command:

```bash
codex mcp add hermes-kanban --url "$HERMES_MCP_URL" \
  --bearer-token-env-var KANBAN_MCP_API_KEY
```

If you previously customized the tracked Hermes block, move its endpoint and any
`mcp_servers.hermes-kanban.tools.<tool>` approval overrides into your user
configuration. The server-level `approval_mode` key is unsupported. The explicit
tool overrides can stay as they are. The old project entry takes precedence
until the cleanup is active. After saving the user settings, restore only the
migrated local change in the tracked file, then update the checkout and reopen
Codex. Verify the intended connection with `codex mcp list`. Keep personal
endpoints and credentials out of shared commits.

The repository no longer supplies `opencode.json`. OpenCode users configure MCP
transports in their own client configuration; shared instructions, skills, and role
adapters remain available.

Codex CLI, the Codex IDE extension, and the ChatGPT desktop app share Codex's configuration
layers. Project configuration overrides user defaults only for this trusted repository.

## Verification

After changing agent configuration:

```bash
# Validate TOML syntax
python3 -c 'import pathlib, tomllib; tomllib.loads(pathlib.Path(".codex/config.toml").read_text())'

# Validate that Codex can parse project configuration and enumerate MCP servers
codex mcp list

# Confirm all adapters and symlinks are present
find .codex -maxdepth 3 -type f -o -type l
```

Run the repository's normal documentation and CI checks when the change also touches
application code or generated artifacts.
