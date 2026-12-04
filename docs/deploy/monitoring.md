# Monitoring Guide: Togather Server

**Target Audience**: Operators, DevOps engineers, and site reliability engineers  
**Time to Setup**: 10-15 minutes  
**Prerequisites**: Running Togather server with Docker Compose

---

## Table of Contents

1. [Overview](#overview)
2. [External monitoring contract](#external-monitoring-contract)
3. [Quick Start](#quick-start)
4. [Configuration](#configuration)
5. [Dashboards](#dashboards)
6. [Metrics Reference](#metrics-reference)
7. [Alerting](#alerting)
8. [Troubleshooting](#troubleshooting)
9. [Best Practices](#best-practices)

---

## Overview

The Togather monitoring stack provides real-time observability into server performance, health status, and deployment metrics using industry-standard tools.

### What's Included

- **Prometheus**: Time-series metrics collection and storage
- **Grafana**: Visualization dashboards and alerting (Phase 2)
- **Pre-configured Dashboard**: Togather Server Overview dashboard with blue/green deployment tracking

### Architecture

```
┌─────────────┐     ┌─────────────┐
│ Blue Server │────▶│  Prometheus │
│   :8080     │     │   :9090     │
└─────────────┘     └──────┬──────┘
                           │
┌─────────────┐            │scrapes     ┌─────────────┐
│Green Server │────────────┘            │   Grafana   │
│   :8080     │                         │   :3000     │
└─────────────┘                         └─────────────┘
                                              │
                                              │visualizes
                                              ▼
                                        ┌─────────────┐
                                        │  Dashboard  │
                                        │  (Browser)  │
                                        └─────────────┘
```

### Resource Requirements

| Component  | CPU    | Memory | Disk  | Notes                          |
|------------|--------|--------|-------|--------------------------------|
| Prometheus | 0.5-1  | 1-2GB  | 5GB   | Grows with retention period    |
| Grafana    | 0.25   | 256MB  | 1GB   | Lightweight visualization      |
| **Total**  | 1-1.5  | 2-3GB  | 6GB   | Additional to server resources |

**Recommended for Production**:
- 8GB RAM minimum (4GB server + 3GB monitoring + 1GB overhead)
- 50GB disk space (database + snapshots + Prometheus retention)

---

## External monitoring contract

For off-box staging monitoring, Caddy on ports 80/443 and Prometheus on port
9090 are the exposed entry points. `BLUE_GREEN_BIND_IP` in `.env.staging` binds
blue port 8081 and green port 8082 to `127.0.0.1`. Direct probes from another
host are expected to time out. See
[staging proxy and slot settings](env-management.md#staging-proxy-trust).

### Serving slot and application health

Use `GET /health` via the public HTTPS hostname to identify the slot serving
traffic. The response includes `slot`, `version`, `git_commit`, `docs_url`, and
the `database`, `http_endpoint`, `job_queue`, `jsonld_contexts`, and `migrations`
checks. Read the top-level `status` along with the HTTP code. All checks must pass
for `status` to be `healthy`, and a `degraded` response can still return HTTP 200.

Run these examples from a workstation that can reach staging. They use Bash,
`curl`, and `jq`.

```bash
curl -sS --max-time 10 'https://staging.toronto.togather.foundation/health' |
  jq -c '{status, version, git_commit, slot, docs_url, checks: (.checks // {} | map_values(.status))}'
```

### Per-slot scrape status

For slot liveness, query Prometheus `up` by `job` and `slot`. The
[slot jobs](../../deploy/config/prometheus.yml) scrape each container's
`/metrics` endpoint. At rest, only the serving slot runs. The stopped slot
normally shows `up=0` and may report a Docker-DNS lookup failure in the target's
`lastError`. Treat that idle-slot result as expected and use the slot named by
`/health` to identify the serving slot's scrape series.

```bash
curl -fsS --max-time 10 --get \
  --data-urlencode 'query=up{job=~"togather-(blue|green)"}' \
  'http://192.46.222.199:9090/api/v1/query' |
  jq -c '.data.result[] | {job: .metric.job, slot: .metric.slot, up: .value[1]}'

curl -fsS --max-time 10 'http://192.46.222.199:9090/api/v1/targets?state=active' |
  jq -c '.data.activeTargets[] | select(.labels.slot == "blue" or .labels.slot == "green") | {slot: .labels.slot, health, lastError}'
```

### Metrics for external checks

| Metric | Watcher use |
|---|---|
| `togather_http_requests_total{status}` | Request counts and error rates by HTTP status |
| `togather_db_connections_in_use` | Acquired database pool connections |
| `togather_db_connections_max_open` | Configured database pool limit |
| `togather_river_jobs_in_flight` | River jobs currently executing |
| `togather_geocoding_failures_total` | Geocoding failure counts and rates |

A labeled counter such as `togather_geocoding_failures_total` may have no series
until its first increment. A successful `rate()` query can then return an empty
vector. After confirming the serving slot is being scraped and the query window
has enough samples, count that absent failure series as zero. Handle query
errors and unavailable scrapes separately.

Calculate pool utilization only when `togather_db_connections_max_open` is
positive. For alert calculations, treat zero as unlimited and skip the
utilization percentage. The current PostgreSQL pool reports a positive limit
once the [database collector](../../internal/metrics/database.go) publishes
its stats.

```bash
curl -fsS --max-time 10 --get \
  --data-urlencode 'query=rate(togather_geocoding_failures_total{slot="blue"}[5m])' \
  'http://192.46.222.199:9090/api/v1/query' |
  jq -c '{status, result: .data.result}'
```

The example filters on `blue`. Use the slot returned by the public health probe
for a live check.

On 2026-12-02, commit `f6928a9` restricted staging's direct slot ports to
loopback. The watcher kept probing those ports on the public IP and raised
false alerts every hour while the site was healthy. The alerts stopped after
the watcher switched to the public `/health` probe.

---

## Quick Start

### Enable Monitoring

**Development (Local)**:

```bash
# Start server with monitoring stack
docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml \
  -f /opt/togather/src/deploy/docker/docker-compose.blue-green.yml \
  --profile monitoring up -d

# Verify containers are running
docker ps | grep togather

# Expected output:
# togather-db          - PostgreSQL database
# togather-server-blue - Blue deployment slot
# togather-server-green - Green deployment slot
# togather-prometheus  - Metrics collection
# togather-grafana     - Visualization
```

**Production**:

Add to `/opt/togather/.env.production`:

```bash
# Enable monitoring stack
ENABLE_MONITORING=true

# Set Grafana admin password (generate: openssl rand -base64 16)
GRAFANA_PASSWORD=change_me_secure_password

# Optional: Active slot tracking
BLUE_ACTIVE_SLOT=true
GREEN_ACTIVE_SLOT=false
```

Then deploy:

```bash
./deploy/scripts/deploy.sh production
```

### Access Dashboards

**Grafana** (Web UI):
- URL: http://localhost:3000
- Username: `admin`
- Password: 
  - Development: `admin` (default)
  - Production: Value from `GRAFANA_PASSWORD` env var

**Prometheus** (Metrics & Targets):
- URL: http://localhost:9090
- No authentication by default
- Check targets: http://localhost:9090/targets

### View Dashboard

1. Log into Grafana at http://localhost:3000
2. Navigate to **Dashboards** → **Togather Server Overview**
3. Select slot filter: `blue`, `green`, or `All` (top left dropdown)
4. Adjust time range (top right)

---

## Configuration

### Environment Variables

| Variable              | Required | Default | Description                                    |
|-----------------------|----------|---------|------------------------------------------------|
| `ENABLE_MONITORING`   | No       | `false` | Enable Prometheus and Grafana containers       |
| `GRAFANA_PASSWORD`    | No       | `admin` | Grafana admin password                         |
| `BLUE_ACTIVE_SLOT`    | No       | `true`  | Mark blue slot as active in metrics            |
| `GREEN_ACTIVE_SLOT`   | No       | `false` | Mark green slot as active in metrics           |
| `PROMETHEUS_RETENTION`| No       | `7d`    | How long Prometheus stores metrics             |

### Prometheus Configuration

Location: `deploy/config/prometheus.yml`

**Default Scrape Targets**:
```yaml
scrape_configs:
  - job_name: 'togather-blue'
    scrape_interval: 15s
    static_configs:
      - targets: ['togather-blue:8080']
        labels:
          slot: 'blue'

  - job_name: 'togather-green'
    scrape_interval: 15s
    static_configs:
      - targets: ['togather-green:8080']
        labels:
          slot: 'green'
```

**Adjusting Scrape Interval**. Set `scrape_interval` on each slot job to change
slot polling. The global value applies to jobs without an override, such as
the Prometheus self-scrape. If you shorten a job's interval, set `scrape_timeout`
to at most that interval.

```yaml
global:
  scrape_interval: 15s     # How often to scrape metrics
  evaluation_interval: 15s # How often to evaluate alert rules
```

- **Lower interval** (5s): More frequent data, higher resource usage
- **Higher interval** (30s-60s): Less frequent data, lower resource usage

**Changing Retention Period**:

Edit `/opt/togather/src/deploy/docker/docker-compose.yml`:

```yaml
prometheus:
  command:
    - '--storage.tsdb.retention.time=30d'  # Keep 30 days instead of 15
```

### Custom Scrape Targets

To monitor additional services:

```yaml
scrape_configs:
  - job_name: 'external-api'
    scrape_interval: 30s
    static_configs:
      - targets: ['api.example.com:9090']
        labels:
          environment: 'production'
          service: 'external-api'
```

### Grafana Configuration

Location: `deploy/config/grafana/grafana.ini`

**Key Settings**:
- Anonymous access: Disabled by default
- Default organization: Togather
- Data source: Prometheus (auto-configured)

**Changing Admin Password** (after first login):

1. Log into Grafana (http://localhost:3000)
2. Navigate to **Configuration** → **Users** → **admin**
3. Click **Change Password**

---

## Dashboards

### Togather Server Overview

Pre-configured dashboard for monitoring blue/green deployment slots.

**Location**: `deploy/config/grafana/dashboards/json/togather-overview.json`

**Panels**:

1. **Server Status & Version**
   - Shows current version and git commit
   - Color-coded by slot (blue/green)
   - Displays active/inactive status

2. **Active Slot Indicator**
   - Shows which slot is currently active
   - Green background = receiving production traffic
   - Uses `togather_app_info{active_slot="true"}` metric

3. **Request Rate**
   - HTTP requests per second
   - Solid lines for each slot
   - Shows traffic distribution

4. **Request Latency**
   - p50, p95, p99 percentiles
   - Solid line (p50), dashed (p95), dotted (p99)
   - Identifies performance degradation

5. **Error Rate**
   - 4xx and 5xx errors per second
   - Tracks client vs. server errors
   - Alert threshold indicators

6. **In-Flight Requests**
   - Concurrent requests being processed
   - Helps identify traffic spikes
   - Normal value: 0-5 (1 is from Prometheus scraper)

7. **Database Connections**
   - Total, In Use, Idle connections
   - Tracks connection pool health
   - Alert on pool exhaustion

8. **Database Query Duration**
   - p50, p95, p99 query latency
   - Identifies slow queries
   - Correlates with request latency

9. **Go Memory Usage**
   - Heap and System memory
   - Tracks memory growth
   - Alert on memory leaks

10. **Goroutines**
    - Active goroutines per slot
    - Identifies goroutine leaks
    - Normal growth with traffic

### Togather Scraper

Dashboard for scraper observability — tracks run outcomes, durations, and per-event processing results across all configured sources.

**Location**: `deploy/config/grafana/dashboards/json/togather-scraper.json`

**Panels**:

1. **Total Scrape Runs (24h)** — Total completed scrape runs in the last 24 hours
2. **Success Rate (24h)** — Percentage of successful runs; threshold: red < 60%, yellow < 80%, green ≥ 80%
3. **Events Created (24h)** — New events added to the library in the last 24 hours
4. **Active Sources (24h)** — Number of distinct sources that ran at least once in 24 hours
5. **Successful Scrapes per Second by Source** — Per-second rate of successful runs, broken out by source
6. **Sources with Errors (24h)** — Table of sources with at least one error run; sorted by error count
7. **p95 Scrape Duration by Source** — 95th-percentile run time per source; red threshold line at 120 seconds
8. **Duration Heatmap** — Distribution of run durations across all sources over time
9. **Event Outcomes Over Time** — Stacked rate of `found`, `created`, `duplicate`, `submitted`, `failed` outcomes
10. **Duplicate Rate by Source (1h)** — Duplicate events as a fraction of found events; threshold: yellow ≥ 25%, red ≥ 50%

### Dashboard Variables

- **`$slot`**: Filter by deployment slot
  - Options: `blue`, `green`, `cli`, `All`
  - Default: `All`

- **Time Range**: Adjustable via top-right controls
  - Last 5m / 15m / 1h / 6h / 24h / 7d
  - Custom range picker

### Creating Custom Dashboards

1. **Via Grafana UI**:
   - Navigate to **+ Create** → **Dashboard**
   - Add panels with PromQL queries
   - Save dashboard
   - Export JSON: **Dashboard Settings** → **JSON Model** → Copy

2. **Save to Repository**:
   ```bash
   # Export dashboard from Grafana API
   curl -u admin:admin http://localhost:3000/api/dashboards/uid/togather-overview \
     | jq '.dashboard' \
     > deploy/config/grafana/dashboards/json/my-custom-dashboard.json
   ```

3. **Auto-load on Startup**:
   - Place JSON in `deploy/config/grafana/dashboards/json/`
   - Restart Grafana container
   - Dashboard appears under **Dashboards**

### Exporting/Importing Dashboards

**Export**:
```bash
# Via API
curl -u admin:$GRAFANA_PASSWORD http://localhost:3000/api/dashboards/uid/DASHBOARD_UID \
  | jq '.dashboard' > dashboard-backup.json

# Via UI: Dashboard Settings → JSON Model → Copy
```

**Import**:
```bash
# Via API
curl -X POST -H "Content-Type: application/json" \
  -d @dashboard-backup.json \
  http://admin:$GRAFANA_PASSWORD@localhost:3000/api/dashboards/db

# Via UI: + Create → Import → Upload JSON file
```

---

## Metrics Reference

### Application Metrics

#### `togather_app_info{version, git_commit, active_slot, slot}`
**Type**: Gauge (always 1)  
**Description**: Application version information  
**Labels**:
- `version`: Semantic version or git commit SHA
- `git_commit`: Full git commit hash
- `active_slot`: `"true"` if receiving production traffic, `"false"` otherwise
- `slot`: Deployment slot (`blue` or `green`)

**Example Query**:
```promql
# Show active slot
togather_app_info{active_slot="true"}

# List all versions
togather_app_info
```

---

### HTTP Metrics

#### `togather_http_requests_total{method, path, status, slot}`
**Type**: Counter  
**Description**: Total number of HTTP requests  
**Labels**:
- `method`: HTTP method (GET, POST, PUT, DELETE)
- `path`: Request path template (e.g., `/api/v1/events`)
- `status`: HTTP status code (200, 404, 500, etc.)
- `slot`: Deployment slot

**Example Queries**:
```promql
# Request rate (requests per second)
rate(togather_http_requests_total[5m])

# Error rate (4xx + 5xx)
rate(togather_http_requests_total{status=~"[45].."}[5m])

# Success rate percentage
100 * rate(togather_http_requests_total{status=~"2.."}[5m]) 
  / rate(togather_http_requests_total[5m])
```

#### `togather_http_request_duration_seconds{method, path, slot}`
**Type**: Histogram  
**Description**: HTTP request latency distribution  
**Buckets**: 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5 seconds

**Example Queries**:
```promql
# p50 latency
histogram_quantile(0.50, 
  rate(togather_http_request_duration_seconds_bucket[5m]))

# p95 latency
histogram_quantile(0.95, 
  rate(togather_http_request_duration_seconds_bucket[5m]))

# p99 latency
histogram_quantile(0.99, 
  rate(togather_http_request_duration_seconds_bucket[5m]))
```

#### `togather_http_requests_in_flight{slot}`
**Type**: Gauge  
**Description**: Number of HTTP requests currently being processed  
**Normal Value**: 0-5 (1 is from Prometheus scraper)

**Example Queries**:
```promql
# Current in-flight requests
togather_http_requests_in_flight

# Max in-flight over time
max_over_time(togather_http_requests_in_flight[5m])
```

#### `togather_http_response_size_bytes{method, path, slot}`
**Type**: Histogram  
**Description**: HTTP response body size distribution

---

### Health Check Metrics

#### `togather_health_status{slot}`
**Type**: Gauge  
**Description**: Overall server health status  
**Values**:
- `0` = Unhealthy (one or more checks failed)
- `1` = Degraded (one or more checks have warnings)
- `2` = Healthy (all checks passed)

**Example Queries**:
```promql
# Current health status
togather_health_status

# Alert if unhealthy
togather_health_status < 2
```

#### `togather_health_check_status{check, slot}`
**Type**: Gauge  
**Description**: Individual health check status  
**Values**:
- `0` = Fail
- `1` = Warn
- `2` = Pass

**Check Names**:
- `database`: PostgreSQL connection
- `migrations`: Schema version verification
- `job_queue`: River job queue operational status
- `jsonld_contexts`: JSON-LD context file availability

**Example Queries**:
```promql
# Show failed checks
togather_health_check_status{status="0"}

# Database health
togather_health_check_status{check="database"}
```

#### `togather_health_check_latency_ms{check, slot}`
**Type**: Gauge  
**Description**: Health check execution latency in milliseconds  
**Note**: Only reported for checks that have measurable latency

**Example Queries**:
```promql
# Database check latency
togather_health_check_latency_ms{check="database"}

# Slowest health check
max(togather_health_check_latency_ms)
```

---

### Database Metrics

#### `togather_db_connections_open{slot}`
**Type**: Gauge  
**Description**: Total number of open database connections (in use + idle)

#### `togather_db_connections_in_use{slot}`
**Type**: Gauge  
**Description**: Number of connections currently executing queries

#### `togather_db_connections_idle{slot}`
**Type**: Gauge  
**Description**: Number of idle connections in the pool

#### `togather_db_connections_max_open{slot}`
**Type**: Gauge  
**Description**: Maximum allowed open connections (from pool config)

**Example Queries**:
```promql
# Connection pool utilization percentage
100 * togather_db_connections_in_use / (togather_db_connections_max_open > 0)

# Alert on pool exhaustion (>80% in use)
togather_db_connections_in_use / (togather_db_connections_max_open > 0) > 0.8
```

---

### Background Job Metrics

#### `togather_idempotency_keys_deleted_total{slot}`
**Type**: Counter  
**Description**: Total number of expired idempotency keys deleted by cleanup job  
**Labels**:
- `slot`: Deployment slot (`blue` or `green`)

**Example Queries**:
```promql
# Total keys deleted across all time
togather_idempotency_keys_deleted_total

# Keys deleted per hour (rate)
rate(togather_idempotency_keys_deleted_total[1h]) * 3600

# Keys deleted in last 24 hours
increase(togather_idempotency_keys_deleted_total[24h])
```

#### `togather_idempotency_cleanup_duration_seconds{slot}`
**Type**: Histogram  
**Description**: Duration of idempotency cleanup job execution in seconds  
**Buckets**: 0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30 seconds

**Example Queries**:
```promql
# p50 cleanup duration
histogram_quantile(0.50,
  rate(togather_idempotency_cleanup_duration_seconds_bucket[5m]))

# p95 cleanup duration
histogram_quantile(0.95,
  rate(togather_idempotency_cleanup_duration_seconds_bucket[5m]))

# p99 cleanup duration (alert if >30s)
histogram_quantile(0.99,
  rate(togather_idempotency_cleanup_duration_seconds_bucket[5m]))

# Average cleanup duration
rate(togather_idempotency_cleanup_duration_seconds_sum[5m])
  / rate(togather_idempotency_cleanup_duration_seconds_count[5m])
```

#### `togather_idempotency_cleanup_errors_total{slot,error_type}`
**Type**: Counter  
**Description**: Total number of idempotency cleanup job failures  
**Labels**:
- `slot`: Deployment slot
- `error_type`: Type of error (`database_error`, etc.)

**Example Queries**:
```promql
# Total cleanup errors
togather_idempotency_cleanup_errors_total

# Error rate per hour
rate(togather_idempotency_cleanup_errors_total[1h]) * 3600

# Errors in last 24 hours
increase(togather_idempotency_cleanup_errors_total[24h])

# Alert if 3 consecutive failures
increase(togather_idempotency_cleanup_errors_total[15m]) >= 3
```

#### `togather_idempotency_keys_table_size{slot}`
**Type**: Gauge  
**Description**: Current number of rows in the idempotency_keys table  
**Note**: Updated after each cleanup job run

**Example Queries**:
```promql
# Current table size
togather_idempotency_keys_table_size

# Table size growth rate
deriv(togather_idempotency_keys_table_size[1h]) * 3600

# Alert if growing >10K keys/day
deriv(togather_idempotency_keys_table_size[24h]) > 10000
```

---

### River Background Job Metrics

The Togather server uses River for background job processing (batch ingestion, cleanup tasks, etc.). These metrics track job queue health and execution performance.

#### `togather_river_jobs_queued_total{kind,slot}`
**Type**: Counter  
**Description**: Total number of jobs queued through River's API  
**Labels**:
- `kind`: Job type (e.g., `batch_ingestion`, `idempotency_cleanup`, `deduplication`)
- `slot`: Deployment slot (`blue` or `green`)

**Note**: Only tracks jobs queued through River's client API. Jobs inserted directly into the database bypass this counter.

**Example Queries**:
```promql
# Total jobs queued by type
sum by (kind) (togather_river_jobs_queued_total)

# Queue rate per job type (jobs/second)
rate(togather_river_jobs_queued_total[5m])

# Jobs queued in last hour by slot and kind
increase(togather_river_jobs_queued_total[1h])
```

#### `togather_river_jobs_in_flight{kind,slot}`
**Type**: Gauge  
**Description**: Current number of jobs actively executing  
**Labels**:
- `kind`: Job type
- `slot`: Deployment slot

**Example Queries**:
```promql
# Total jobs currently executing
sum(togather_river_jobs_in_flight)

# In-flight jobs by type
sum by (kind) (togather_river_jobs_in_flight)

# Alert if jobs stuck in-flight for >5 minutes
# (requires tracking duration separately)
togather_river_jobs_in_flight > 0

# Alert if queue depth grows (more queuing than completing)
increase(togather_river_jobs_queued_total[5m]) 
  > increase(togather_river_jobs_completed_total[5m])
```

#### `togather_river_job_duration_seconds{kind,slot}`
**Type**: Histogram  
**Description**: Job execution duration in seconds  
**Buckets**: 0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 60, 300 seconds  
**Labels**:
- `kind`: Job type
- `slot`: Deployment slot

**Example Queries**:
```promql
# p50 (median) job duration by type
histogram_quantile(0.50,
  sum by (kind, le) (rate(togather_river_job_duration_seconds_bucket[5m])))

# p95 job duration (latency target)
histogram_quantile(0.95,
  rate(togather_river_job_duration_seconds_bucket[5m]))

# p99 job duration (detect outliers)
histogram_quantile(0.99,
  rate(togather_river_job_duration_seconds_bucket[5m]))

# Average duration per job type
rate(togather_river_job_duration_seconds_sum[5m])
  / rate(togather_river_job_duration_seconds_count[5m])

# Alert if p95 duration >60s for batch ingestion
histogram_quantile(0.95,
  rate(togather_river_job_duration_seconds_bucket{kind="batch_ingestion"}[5m])) > 60
```

#### `togather_river_jobs_completed_total{kind,slot,result}`
**Type**: Counter  
**Description**: Total number of completed jobs by result  
**Labels**:
- `kind`: Job type
- `slot`: Deployment slot
- `result`: Execution result (`success` or `error`)

**Example Queries**:
```promql
# Total completions by result
sum by (result) (togather_river_jobs_completed_total)

# Success rate per job type
sum by (kind) (rate(togather_river_jobs_completed_total{result="success"}[5m]))
  / sum by (kind) (rate(togather_river_jobs_completed_total[5m]))

# Error rate (errors per second)
sum(rate(togather_river_jobs_completed_total{result="error"}[5m]))

# Failed jobs in last hour
increase(togather_river_jobs_completed_total{result="error"}[1h])

# Alert if error rate >5% for any job type
sum by (kind) (rate(togather_river_jobs_completed_total{result="error"}[5m]))
  / sum by (kind) (rate(togather_river_jobs_completed_total[5m])) > 0.05

# Alert if 3+ consecutive failures
increase(togather_river_jobs_completed_total{result="error"}[15m]) >= 3
```

**Common Dashboard Panels**:

1. **Job Queue Depth** (shows backlog):
   ```promql
   sum by (kind) (togather_river_jobs_in_flight)
   ```

2. **Job Throughput** (jobs/sec by type):
   ```promql
   sum by (kind) (rate(togather_river_jobs_completed_total[5m]))
   ```

3. **Job Success Rate** (%):
   ```promql
   100 * (
     sum by (kind) (rate(togather_river_jobs_completed_total{result="success"}[5m]))
     / sum by (kind) (rate(togather_river_jobs_completed_total[5m]))
   )
   ```

4. **Job Duration Heatmap**:
   ```promql
   sum by (le) (rate(togather_river_job_duration_seconds_bucket[5m]))
   ```

---

### Scraper Metrics

The Togather server instruments its four-tier event scraper (Tier 0: JSON-LD extraction, Tier 1: Colly CSS selectors, Tier 2: headless browser, Tier 3: GraphQL API). These metrics track scrape run outcomes, duration, and per-event processing results across configured sources and ad-hoc URL scrapes.

#### Metric Summary

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `togather_scraper_runs_total` | Counter | `source`, `tier`, `result`, `slot` | Total completed scrape runs by outcome |
| `togather_scraper_run_duration_seconds` | Histogram | `source`, `tier`, `slot` | Scrape run duration in seconds |
| `togather_scraper_events_total` | Counter | `source`, `tier`, `outcome`, `slot` | Total events processed by the scraper, by outcome |

#### Label Values

- **`source`**: Configured source name (e.g., `harbourfront-centre`) or the hostname for ad-hoc `ScrapeURL` calls
- **`tier`**: Scraper tier — `"0"` (JSON-LD / Tier 0), `"1"` (Colly CSS / Tier 1), `"2"` (headless browser / Tier 2), or `"3"` (GraphQL API / Tier 3)
- **`result`** (`scraper_runs_total` only): `"success"`, `"error"`, `"dry_run"`
  - **Note**: `"error"` takes priority over `"dry_run"` — a dry-run that returns an error is classified as `"error"`, not `"dry_run"`
- **`outcome`** (`scraper_events_total` only): `"found"`, `"submitted"`, `"created"`, `"duplicate"`, `"failed"`
  - **Note**: Zero-count outcomes are not emitted to avoid label cardinality pollution — only outcomes that actually occur appear in the time series
- **`slot`**: Deployment slot (`blue`, `green`, `cli`, or `unknown`)

#### `togather_scraper_runs_total{source,tier,result,slot}`
**Type**: Counter  
**Description**: Total number of completed scrape runs  
**Labels**:
- `source`: Source name or hostname
- `tier`: Scraper tier (`"0"` or `"1"`)
- `result`: Run outcome (`success`, `error`, or `dry_run`)
- `slot`: Deployment slot

**Example Queries**:
```promql
# Scrape success rate per source (last hour)
sum by (source) (increase(togather_scraper_runs_total{result="success"}[1h]))
  / sum by (source) (increase(togather_scraper_runs_total[1h]))

# Failed runs in last 24 hours
sum by (source) (increase(togather_scraper_runs_total{result="error"}[24h]))

# Total runs by tier and result
sum by (tier, result) (togather_scraper_runs_total)

# Alert if error rate >20% for any source
sum by (source) (rate(togather_scraper_runs_total{result="error"}[1h]))
  / sum by (source) (rate(togather_scraper_runs_total[1h])) > 0.20
```

#### `togather_scraper_run_duration_seconds{source,tier,slot}`
**Type**: Histogram  
**Buckets**: 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300 seconds  
**Description**: Scrape run duration in seconds  
**Labels**:
- `source`: Source name or hostname
- `tier`: Scraper tier (`"0"` or `"1"`)
- `slot`: Deployment slot

**Example Queries**:
```promql
# p95 scrape duration per source (last 5 minutes)
histogram_quantile(0.95,
  sum by (source, le) (rate(togather_scraper_run_duration_seconds_bucket[5m])))

# p50 (median) duration per tier
histogram_quantile(0.50,
  sum by (tier, le) (rate(togather_scraper_run_duration_seconds_bucket[5m])))

# Average scrape duration per source
rate(togather_scraper_run_duration_seconds_sum[5m])
  / rate(togather_scraper_run_duration_seconds_count[5m])

# Alert if p95 duration >120s for any source
histogram_quantile(0.95,
  sum by (source, le) (rate(togather_scraper_run_duration_seconds_bucket[5m]))) > 120
```

#### `togather_scraper_events_total{source,tier,outcome,slot}`
**Type**: Counter  
**Description**: Total number of events processed by the scraper, by outcome  
**Labels**:
- `source`: Source name or hostname
- `tier`: Scraper tier (`"0"` or `"1"`)
- `outcome`: Event processing result (`found`, `submitted`, `created`, `duplicate`, `failed`)
- `slot`: Deployment slot

**Note**: Zero-count outcomes are not emitted — only outcomes that actually occur during a run produce time series, preventing sparse label cardinality.

**Example Queries**:
```promql
# Events created per source per day
sum by (source) (increase(togather_scraper_events_total{outcome="created"}[24h]))

# Duplicate rate per source (last hour)
sum by (source) (increase(togather_scraper_events_total{outcome="duplicate"}[1h]))
  / sum by (source) (increase(togather_scraper_events_total{outcome="found"}[1h]))

# Failed event processing in last hour
sum by (source) (increase(togather_scraper_events_total{outcome="failed"}[1h]))

# All event outcomes for a specific source
togather_scraper_events_total{source="harbourfront-centre"}
```

**Common Dashboard Panels**:

1. **Scrape Success Rate** (% by source):
   ```promql
   100 * (
     sum by (source) (rate(togather_scraper_runs_total{result="success"}[1h]))
     / sum by (source) (rate(togather_scraper_runs_total[1h]))
   )
   ```

2. **Events Created per Source** (per day):
   ```promql
   sum by (source) (increase(togather_scraper_events_total{outcome="created"}[24h]))
   ```

3. **p95 Scrape Duration Heatmap**:
   ```promql
   histogram_quantile(0.95,
     sum by (source, le) (rate(togather_scraper_run_duration_seconds_bucket[5m])))
   ```

4. **Failed Runs (last 24h)**:
   ```promql
   sum by (source) (increase(togather_scraper_runs_total{result="error"}[24h]))
   ```

**Notes on `dry_run` result**:

The `dry_run` result label is emitted when the CLI `--dry-run` flag is used (via `server scrape source <name> --dry-run`). This lets you distinguish testing runs from live production scrapes in dashboards and alerts. If a dry-run encounters an error, the run is recorded as `"error"` rather than `"dry_run"`.

---

### Go Runtime Metrics

Prometheus automatically collects Go runtime metrics with the `go_` prefix:

#### `go_goroutines{slot}`
**Type**: Gauge  
**Description**: Number of active goroutines

**Example Queries**:
```promql
# Current goroutines
go_goroutines

# Goroutine growth rate
deriv(go_goroutines[5m])
```

#### `go_memstats_heap_alloc_bytes{slot}`
**Type**: Gauge  
**Description**: Bytes of allocated heap objects

#### `go_memstats_sys_bytes{slot}`
**Type**: Gauge  
**Description**: Total bytes of memory obtained from the OS

**Example Queries**:
```promql
# Heap memory in MB
go_memstats_heap_alloc_bytes / 1024 / 1024

# System memory in MB
go_memstats_sys_bytes / 1024 / 1024

# Memory growth rate
deriv(go_memstats_heap_alloc_bytes[5m])
```

---

## Alerting

> **Note**: Alerting is planned for Phase 2. This section provides guidelines for when it's implemented.

### Alert Rules (Planned)

Location: `deploy/config/prometheus/alerts.yml`

**Example Rules**:

```yaml
groups:
  - name: togather-server
    interval: 30s
    rules:
      # High error rate
      - alert: HighErrorRate
        expr: |
          rate(togather_http_requests_total{status=~"5.."}[5m]) > 10
        for: 5m
        labels:
          severity: critical
        annotations:
          summary: "High 5xx error rate on {{ $labels.slot }}"
          description: "Error rate is {{ $value | humanize }} req/s"

      # High latency
      - alert: HighLatency
        expr: |
          histogram_quantile(0.95,
            rate(togather_http_request_duration_seconds_bucket[5m])) > 1
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: "High p95 latency on {{ $labels.slot }}"
          description: "p95 latency is {{ $value | humanize }}s"

      # Database connection pool exhaustion
      - alert: DatabasePoolExhausted
        expr: |
          togather_db_connections_in_use / (togather_db_connections_max_open > 0) > 0.8
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "Database connection pool exhausted on {{ $labels.slot }}"
          description: "Pool utilization is {{ $value | humanizePercentage }}"

      # Service unhealthy
      - alert: ServiceUnhealthy
        expr: togather_health_status < 2
        for: 2m
        labels:
          severity: critical
        annotations:
          summary: "Service unhealthy on {{ $labels.slot }}"
          description: "Health status: {{ $value }} (0=unhealthy, 1=degraded, 2=healthy)"

      # Goroutine leak
      - alert: GoroutineLeak
        expr: |
          deriv(go_goroutines[10m]) > 100
        for: 30m
        labels:
          severity: warning
        annotations:
          summary: "Potential goroutine leak on {{ $labels.slot }}"
          description: "Goroutines growing at {{ $value | humanize }} per second"

      # Idempotency cleanup job failing
      - alert: IdempotencyCleanupFailing
        expr: |
          increase(togather_idempotency_cleanup_errors_total[15m]) >= 3
        for: 5m
        labels:
          severity: critical
        annotations:
          summary: "Idempotency cleanup job failing on {{ $labels.slot }}"
          description: "{{ $value }} cleanup failures in last 15 minutes"

      # Idempotency cleanup job slow
      - alert: IdempotencyCleanupSlow
        expr: |
          histogram_quantile(0.95,
            rate(togather_idempotency_cleanup_duration_seconds_bucket[5m])) > 30
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: "Idempotency cleanup job slow on {{ $labels.slot }}"
          description: "p95 cleanup duration is {{ $value | humanize }}s (threshold: 30s)"

      # Idempotency table growing too fast
      - alert: IdempotencyTableGrowthHigh
        expr: |
          deriv(togather_idempotency_keys_table_size[1h]) * 24 > 10000
        for: 30m
        labels:
          severity: warning
        annotations:
          summary: "Idempotency keys table growing rapidly on {{ $labels.slot }}"
          description: "Table growing at {{ $value | humanize }} keys/day (threshold: 10K/day)"
```

#### River Background Jobs

```yaml
groups:
  - name: river_jobs
    interval: 15s
    rules:
      # Alert if job error rate exceeds 5%
      - alert: RiverJobHighErrorRate
        expr: |
          sum by (kind) (rate(togather_river_jobs_completed_total{result="error"}[5m]))
            / sum by (kind) (rate(togather_river_jobs_completed_total[5m])) > 0.05
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "High error rate for {{ $labels.kind }} jobs"
          description: "Job type {{ $labels.kind }} has {{ $value | humanizePercentage }} error rate (threshold: 5%)"

      # Alert if 3+ consecutive job failures
      - alert: RiverJobConsecutiveFailures
        expr: increase(togather_river_jobs_completed_total{result="error"}[15m]) >= 3
        labels:
          severity: critical
        annotations:
          summary: "Multiple consecutive failures for {{ $labels.kind }} on {{ $labels.slot }}"
          description: "{{ $value }} failures in 15 minutes for job type {{ $labels.kind }}"

      # Alert if jobs stuck in-flight for >5 minutes
      - alert: RiverJobsStuckInFlight
        expr: |
          togather_river_jobs_in_flight > 0
          and
          changes(togather_river_jobs_in_flight[5m]) == 0
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "Jobs stuck executing on {{ $labels.slot }}"
          description: "{{ $value }} {{ $labels.kind }} jobs have been in-flight for >5 minutes without change"

      # Alert if p95 duration exceeds 60s for batch ingestion
      - alert: RiverBatchIngestionSlow
        expr: |
          histogram_quantile(0.95,
            rate(togather_river_job_duration_seconds_bucket{kind="batch_ingestion"}[5m])) > 60
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: "Batch ingestion jobs running slow on {{ $labels.slot }}"
          description: "p95 duration is {{ $value | humanizeDuration }} (threshold: 60s)"

      # Alert if queue depth growing (more queuing than completing)
      - alert: RiverJobQueueGrowing
        expr: |
          increase(togather_river_jobs_queued_total[5m]) 
            > 1.5 * increase(togather_river_jobs_completed_total[5m])
        for: 15m
        labels:
          severity: warning
        annotations:
          summary: "Job queue depth growing for {{ $labels.kind }}"
          description: "Queue is growing faster than jobs are completing (may indicate worker saturation)"
```

### Notification Channels (Planned)

**ntfy.sh** (Simple, no signup):
```yaml
alertmanager:
  route:
    receiver: 'ntfy'
  receivers:
    - name: 'ntfy'
      webhook_configs:
        - url: 'https://ntfy.sh/togather-prod-alerts'
          send_resolved: true
```

**Slack**:
```yaml
receivers:
  - name: 'slack'
    slack_configs:
      - api_url: '$SLACK_WEBHOOK_URL'
        channel: '#alerts'
```

---

## Troubleshooting

### Prometheus Not Scraping Metrics

**Symptom**: Dashboard shows "No data" or empty graphs

**Solutions**:

1. **Check Prometheus targets**:
   ```bash
   # Open Prometheus UI
   open http://localhost:9090/targets
   
   # Check whether the serving slot is DOWN. The idle slot is expected to be DOWN.
   ```

2. **Verify the serving slot exposes metrics**. On the deployment host, run
   the command for the slot named by the public health probe.
   ```bash
   # Blue slot
   curl http://localhost:8081/metrics | head -20
   
   # Green slot
   curl http://localhost:8082/metrics | head -20
   
   # Should show Prometheus-format metrics
   ```

3. **Check Prometheus logs**:
   ```bash
   docker logs togather-prometheus
   
   # Look for errors like:
   # - "connection refused"
   # - "context deadline exceeded"
   # - "no such host"
   ```

4. **Verify network connectivity**:
   ```bash
   # From Prometheus to the serving slot (blue in this example)
   docker exec togather-prometheus wget -O- http://togather-blue:8080/metrics
   ```

---

### Grafana Shows "Data source connected, but no labels received"

**Symptom**: Grafana can connect to Prometheus, but dashboards are empty

**Solutions**:

1. **Test Prometheus data source**:
   - Navigate to **Configuration** → **Data Sources** → **Prometheus**
   - Click **Test**
   - Should show "Data source is working"

2. **Check if metrics exist in Prometheus**:
   ```bash
   # Query Prometheus directly
   curl -s 'http://localhost:9090/api/v1/query?query=togather_http_requests_total' | jq
   
   # Should return result.length > 0
   ```

3. **Verify scrape interval hasn't passed**:
   - Wait 15-30 seconds after starting containers
   - Prometheus scrapes every 15s by default

4. **Check Grafana logs**:
   ```bash
   docker logs togather-grafana
   ```

---

### Dashboard Variables Not Working

**Symptom**: `$slot` dropdown is empty or shows "No options found"

**Solutions**:

1. **Check variable query**:
   - **Dashboard Settings** → **Variables** → **slot**
   - Query should be: `label_values(togather_app_info, slot)`

2. **Verify metric labels exist**:
   ```bash
   curl -s 'http://localhost:9090/api/v1/query?query=togather_app_info' \
     | jq '.data.result[].metric.slot'
   ```

3. **Refresh dashboard**:
   - Click **🔄** icon next to time range picker

---

### High Memory Usage

**Symptom**: Prometheus container using excessive memory (>4GB)

**Solutions**:

1. **Reduce retention period**:
   ```yaml
   # /opt/togather/src/deploy/docker/docker-compose.yml
   prometheus:
     command:
       - '--storage.tsdb.retention.time=7d'  # Reduce from 15d
   ```

2. **Decrease slot scrape frequency**. In `deploy/config/prometheus.yml`,
   increase `scrape_interval` from 15s to 30s on both `togather-blue` and
   `togather-green`.

3. **Check disk usage**:
   ```bash
   docker exec togather-prometheus df -h /prometheus
   ```

---

### "No data points" on Specific Panels

**Symptom**: Some panels work, others show "No data points"

**Solutions**:

1. **Check panel query**:
   - Edit panel → **Query** tab
   - Click **Query Inspector** → **Refresh**
   - Look for PromQL syntax errors

2. **Verify metric exists**:
   ```bash
   # Replace with metric from broken panel
   curl -s 'http://localhost:9090/api/v1/query?query=METRIC_NAME' | jq
   ```

3. **Check time range**:
   - Ensure time range includes data
   - Try "Last 5 minutes" to see most recent data

---

### Health Check Metrics Not Updating

**Symptom**: `togather_health_status` stuck at old value

**Solutions**:

1. **Trigger the serving slot health check**. On the deployment host, run
   the command for the slot named by the public health probe.
   ```bash
   # Health checks update on every /health request
   curl http://localhost:8081/health
   curl http://localhost:8082/health
   ```

2. **Check health handler logs**:
   ```bash
   docker logs togather-server-blue | grep health
   docker logs togather-server-green | grep health
   ```

3. **Verify metric exists**:
   ```bash
   curl http://localhost:8081/metrics | grep togather_health
   ```

---

### Cleanup Job Metrics Not Appearing

**Symptom**: `togather_idempotency_*` metrics don't show in Prometheus

**Explanation**: Cleanup job metrics only appear after the job runs at least once. Prometheus doesn't expose counter/histogram metrics until they have data.

**Solutions**:

1. **Check if cleanup job has run**:
   ```bash
   # Query River job queue database
   docker exec togather-db psql -U togather -d togather -c \
     "SELECT id, state, created_at, finalized_at, errors 
      FROM river_job 
      WHERE kind = 'idempotency_cleanup' 
      ORDER BY created_at DESC 
      LIMIT 5;"
   ```

2. **Manually trigger cleanup job** (for testing):
   ```bash
   # Insert a cleanup job into River queue
   docker exec togather-db psql -U togather -d togather -c \
     "INSERT INTO river_job (kind, args, max_attempts, priority, queue, scheduled_at) 
      VALUES ('idempotency_cleanup', '{}', 3, 1, 'default', NOW());"
   ```

3. **Wait for next scheduled run**:
   - Cleanup jobs are typically scheduled periodically (check deployment configuration)
   - Default schedule: Every 1 hour (configurable)

4. **Check server logs for cleanup execution**:
   ```bash
   docker logs togather-server-blue 2>&1 | grep "idempotency cleanup"
   docker logs togather-server-green 2>&1 | grep "idempotency cleanup"
   
   # Expected output:
   # {"level":"info","slot":"blue","attempt":1,"time":"...","message":"starting idempotency cleanup job"}
   # {"level":"info","slot":"blue","deleted_count":42,"duration_seconds":0.123,"time":"...","message":"idempotency cleanup job completed"}
   ```

5. **Verify metrics appear after job runs**:
   ```bash
   # Wait for job to complete, then check metrics
   curl http://localhost:8081/metrics | grep togather_idempotency
   
   # Should show:
   # togather_idempotency_keys_deleted_total{slot="blue"} 42
   # togather_idempotency_cleanup_duration_seconds_bucket{slot="blue",le="0.5"} 1
   # ...
   ```

---

## Best Practices

### Monitoring Strategy

1. **Start with Overview Dashboard**
   - Get familiar with normal baseline metrics
   - Identify patterns (daily traffic cycles, etc.)
   - Screenshot baseline for comparison

2. **Set Up Alerting** (Phase 2)
   - Start with critical alerts only (health, errors)
   - Gradually add warning alerts (latency, resources)
   - Avoid alert fatigue (too many non-actionable alerts)

3. **Regular Reviews**
   - Weekly: Review error rates, latency trends
   - Monthly: Check resource growth, plan capacity
   - After incidents: Update dashboards/alerts based on learnings

### Dashboard Maintenance

1. **Keep Dashboards in Git**
   - Export after UI changes:
     ```bash
     curl -u admin:admin http://localhost:3000/api/dashboards/uid/togather-overview \
       | jq '.dashboard' \
       > deploy/config/grafana/dashboards/json/togather-overview.json
     ```

2. **Follow Design Guidelines**
   - See `grafana-dashboard-guidelines.md`
   - Use consistent colors for blue/green slots
   - Apply line style differentiation (solid/dashed/dotted)

3. **Test Dashboard Changes**
   - Select "All" in `$slot` dropdown
   - Verify both slots are visible and distinguishable
   - Check grayscale/colorblind rendering

### Performance Optimization

1. **Optimize PromQL Queries**
   - Use recording rules for expensive queries
   - Aggregate before querying: `sum(rate(...)) by (slot)`
   - Avoid `rate()` over long time windows in dashboards

2. **Manage Data Retention**
   - Balance retention vs. disk space
   - Archive old data to object storage if needed
   - Clean up unused metrics

3. **Resource Limits**
   ```yaml
   # /opt/togather/src/deploy/docker/docker-compose.yml
   prometheus:
     deploy:
       resources:
         limits:
           cpus: '2'
           memory: 2G
   ```

### Security

1. **Change Default Credentials**
   - Set `GRAFANA_PASSWORD` in production
   - Use strong, randomly generated passwords
   - Store secrets in secrets manager (Phase 2)

2. **Network Isolation**
   - Prometheus/Grafana should NOT be exposed to public internet
   - Use VPN or SSH tunnel to access dashboards
   - Add authentication proxy if external access needed

3. **Access Control** (Phase 2)
   - Create separate Grafana users for operators
   - Use viewer role for read-only access
   - Enable audit logging

---

## Next Steps

### Phase 2 Enhancements

- [ ] **Alerting**: Configure Prometheus Alertmanager with notification channels
- [ ] **Log Aggregation**: Integrate Loki for centralized logging
- [ ] **Distributed Tracing**: Add OpenTelemetry for request tracing (see note below)
- [ ] **Custom Metrics**: Add business metrics (events created, organizations, etc.)
- [ ] **SLO Dashboards**: Track service level objectives and error budgets

#### OpenTelemetry Status

OpenTelemetry dependencies appear in `go.mod` as **indirect** dependencies (pulled in by testcontainers-go/Docker client), but **no active tracing instrumentation is implemented**.

Current observability stack:
- **Logs**: Structured logging with zerolog, request correlation IDs
- **Metrics**: Prometheus metrics (HTTP, health, database, background jobs)
- **Tracing**: Planned for Phase 2

This is intentional - following the project's "Simplicity Over Cleverness" principle. Distributed tracing will be added when:
1. The system has multiple services that need correlation
2. Federation requires cross-instance request tracking
3. Performance debugging requires span-level visibility

For now, correlation IDs in logs + Prometheus metrics provide sufficient observability for a single-instance deployment.

### Learning Resources

- **Prometheus Documentation**: https://prometheus.io/docs/
- **PromQL Guide**: https://prometheus.io/docs/prometheus/latest/querying/basics/
- **Grafana Documentation**: https://grafana.com/docs/
- **Togather Grafana Guidelines**: `grafana-dashboard-guidelines.md`

---

## Getting Help

- **Dashboard Issues**: Check `grafana-dashboard-guidelines.md`
- **Deployment Issues**: See `troubleshooting.md`
- **Metric Questions**: View `/metrics` endpoint directly: `curl http://localhost:8081/metrics`
- **Report Bugs**: https://github.com/Togather-Foundation/server/issues

---

**Version**: 1.0.0  
**Last Updated**: 2026-01-30  
**Maintained By**: Togather DevOps Team
