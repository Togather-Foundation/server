---
name: agentmap-maintain
description: Read and maintain AGENT:NAV blocks in Markdown files.
---
<!-- agentmap:init -->
## Reading Markdown Files

Read skill entry points in full and follow their links to references as needed.

AGENT:NAV placement and shape:

- AGENT:NAV appears immediately after any frontmatter.
- Files over 50 lines get a nav block with section entries.
- Files under 50 lines get a purpose-only block (and may include `see`).

Read the first 50 lines first then use the nav block to jump to the section you need.

- If purpose doesn't match your task; stop reading.
- Use s;n line ranges: Read(offset=s; limit=n) for the section you need.
- If a description has `>` hints (e.g. `topic>sub1;sub2;sub3`); scan the hints to find the right subsection before reading the whole parent section.
- Check see before searching; the file you need may be listed.
- If line numbers seem off; grep for the heading as fallback.

## Before Committing Markdown Changes

The `skills/**` exclusion in `agentmap.yml` applies to repository-wide scans.
An explicit path such as `agentmap update skills` bypasses the exclusion and
can regenerate the blocks. Filter skill paths out of explicit commands.
For example, list changed Markdown files outside `skills/` with:

```bash
git diff --name-only --diff-filter=ACMR HEAD -- '*.md' ':(exclude)skills/**'
```

1. Run `agentmap update <changed files>` for the remaining indexed files. Skip
   this step if none changed.
2. Review output for sections marked content-changed or new.
3. Read flagged sections and update their descriptions in the nav block.
4. Remove any generated `files[]` index from the root `AGENTS.md` to keep its automatically loaded context small. Preserve section-navigation blocks in other files.
5. Commit.
<!-- /agentmap:init -->
