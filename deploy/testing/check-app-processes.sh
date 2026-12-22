#!/usr/bin/env bash
# Read-only container process check. Run on the Docker host after scrapes settle.
set -euo pipefail

if [[ $# -ne 1 ]]; then
    echo "Usage: $0 <running-app-container>" >&2
    exit 2
fi

container=$1
if [[ $(docker inspect --format '{{.HostConfig.Init}}' "$container") != true ]]; then
    echo "FAIL: Docker init is not enabled for $container" >&2
    exit 1
fi

# Inspect the container PID namespace directly: docker top can omit zombies.
# Retry once to allow normal short-lived exits to be reaped before failing.
processes=$(docker exec "$container" ps -o pid,ppid,stat,comm)
zombies=$(awk 'NR > 1 && $3 ~ /^Z/' <<< "$processes")
if [[ -n $zombies ]]; then
    sleep 5
    processes=$(docker exec "$container" ps -o pid,ppid,stat,comm)
    zombies=$(awk 'NR > 1 && $3 ~ /^Z/' <<< "$processes")
fi

if [[ -n $zombies ]]; then
    echo "FAIL: $container has zombies after a five-second grace period (PID PPID STAT COMMAND)" >&2
    printf '%s\n' "$zombies" >&2
    exit 1
fi

echo "PASS: Docker init enabled and no zombies in $container"
