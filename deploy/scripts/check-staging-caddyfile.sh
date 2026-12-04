#!/usr/bin/env bash
# Check that the Toronto staging site serves both names. Read the Caddyfile on stdin.
set -euo pipefail

if ! awk '
    /^[^[:space:]#].*\{[[:space:]]*$/ {
        sub(/[[:space:]]*\{[[:space:]]*$/, "")
        count = split($0, hosts, /[[:space:]]*,[[:space:]]*/)
        canonical = alias = 0
        for (i = 1; i <= count; i++) {
            if (hosts[i] == "staging.toronto.togather.foundation") canonical = 1
            if (hosts[i] == "togather.ryankelln.com") alias = 1
        }
        if (canonical && alias) found = 1
    }
    END { exit !found }
'; then
    echo "ERROR: The staging Caddyfile must serve staging.toronto.togather.foundation and togather.ryankelln.com in the same site block." >&2
    exit 1
fi
