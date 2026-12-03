#!/usr/bin/env bash
# Regression fixtures for docs lint coverage. No network or server required.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT

mkdir -p "$fixture"/{scripts,docs,skills/example,agents,web/api-docs}
cp "$root"/scripts/check-doc-{links,params}.sh "$fixture/scripts/"
touch "$fixture/README.md"
printf '%s\n' '# Reviewer' > "$fixture/agents/reviewer.md"
printf '%s\n' '[Reviewer](agents/reviewer.md)' > "$fixture/AGENTS.md"
printf '%s\n' '# Runbook' > "$fixture/docs/runbook.md"
cat > "$fixture/skills/example/SKILL.md" <<'DOC'
[Runbook](../../docs/runbook.md)
[Runbook on GitHub](https://github.com/Togather-Foundation/server/blob/main/docs/runbook.md)
[External](https://example.test/other)
DOC
printf '%s\n' '/api/v1/events?limit=1' > "$fixture/web/api-docs/quickstart.md"
printf '%s\n' '/api/v1/events?badVendoredParam=1' > "$fixture/web/api-docs/vendor.html"

"$fixture/scripts/check-doc-links.sh"
"$fixture/scripts/check-doc-params.sh"

expect_failure() {
    local script="$1" expected="$2" output
    if output="$("$fixture/scripts/$script" 2>&1)"; then
        echo "Expected $script to reject $expected" >&2
        return 1
    fi
    if ! printf '%s\n' "$output" | grep -F "$expected"; then
        printf '%s\n' "$output" >&2
        return 1
    fi
}

printf '%s\n' '[Missing local](missing.md)' \
    '[Missing on GitHub](https://github.com/Togather-Foundation/server/blob/main/docs/deleted.md)' \
    >> "$fixture/skills/example/SKILL.md"
expect_failure check-doc-links.sh 'BROKEN  missing.md'
expect_failure check-doc-links.sh 'BROKEN  https://github.com/Togather-Foundation/server/blob/main/docs/deleted.md'
printf '%s\n' '[Missing reviewer](agents/missing-reviewer.md)' >> "$fixture/AGENTS.md"
expect_failure check-doc-links.sh 'BROKEN  agents/missing-reviewer.md'

printf '%s\n' '/api/v1/events?badMarkdownParam=1' > "$fixture/web/api-docs/quickstart.md"
printf '%s\n' '/api/v1/events?badHTMLParam=1' > "$fixture/web/api-docs/quickstart.html"
expect_failure check-doc-params.sh '?badMarkdownParam='
expect_failure check-doc-params.sh '?badHTMLParam='
