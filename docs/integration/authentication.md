# Authentication Guide

**Version:** 0.1.0  
**Date:** 2026-01-27  
**Status:** Living Document

This document provides comprehensive authentication and authorization guidance for integrating with the Togather SEL API. It covers API key management, role-based access control, rate limiting, and security best practices.

For API endpoint details, see [api-guide.md](api-guide.md). For security architecture, see [../contributors/security.md](../contributors/security.md).

---

## Table of Contents

1. [Authentication Overview](#authentication-overview)
2. [Roles and Permissions](#roles-and-permissions)
3. [API Keys](#api-keys)
4. [Developer Self-Service](#developer-self-service)
5. [JWT Authentication](#jwt-authentication)
6. [Rate Limiting](#rate-limiting)
7. [Making Authenticated Requests](#making-authenticated-requests)
8. [Error Handling](#error-handling)
9. [Security Best Practices](#security-best-practices)
10. [Troubleshooting](#troubleshooting)

---

## Authentication Overview

The SEL API uses **two authentication methods** depending on your use case:

| Method | Use Case | Lifetime | Example Users |
|--------|----------|----------|---------------|
| **API Keys** | Long-lived integrations (scrapers, batch jobs) | No expiration (rotatable) | Event scrapers, data feeds |
| **JWT Tokens** | Interactive sessions (admin dashboard, admin API) | 24 hours (configurable) | Admin users |

**For automated admin access**, use the [Token Exchange endpoint](#token-exchange-sts-pattern) to exchange an admin-role API key for a short-lived JWT.

### Public Access

**No authentication required** for:
- Reading published events (`GET /api/v1/events`)
- Viewing event details (`GET /api/v1/events/{id}`)
- Reading places and organizations

Public endpoints are **rate-limited** to 60 requests/minute per IP address.

### Authenticated Access

**Authentication required** for:
- Creating events (`POST /api/v1/events`)
- Updating events (`PUT /api/v1/events/{id}`)
- Deleting events (`DELETE /api/v1/admin/events/{id}`)
- Admin operations (`/api/v1/admin/*`)

---

## Roles and Permissions

SEL uses **Role-Based Access Control (RBAC)** with three roles:

### Public (Unauthenticated)

**Permissions:**
- ✅ Read published events, places, organizations
- ✅ Search events (semantic and full-text)
- ✅ Export public data (JSON-LD, N-Triples)
- ❌ Create, update, or delete any resources

**Rate Limit**: [Shared per-IP quota](#rate-limiting)

**Use Case**: Public web apps, mobile apps, general consumers

### Agent (Authenticated)

**Permissions:**
- ✅ All public permissions
- ✅ Create events (`POST /api/v1/events`)
- ✅ Create places and organizations (via event creation)
- ✅ Submit events (`POST /api/v1/events`)
- ❌ Update or delete events created by others
- ❌ Access admin endpoints

**Rate Limit**: [Shared per-IP quota](#rate-limiting)

**Use Case**: Event scrapers, partner integrations, data feeds

### Admin (Authenticated)

**Permissions:**
- ✅ All agent permissions
- ✅ Delete events (`DELETE /api/v1/admin/events/{id}`)
- ✅ Create API keys (`POST /api/v1/admin/api-keys`)
- ✅ Configure federation nodes
- ✅ View system metrics and logs

**Rate Limit**: [Shared per-IP quota](#rate-limiting)

**Use Case**: System administrators, DevOps

---

## Developer Self-Service

Developers can manage their own API keys through a self-service portal, reducing admin overhead while maintaining security controls.

### Developer Onboarding

There are two ways developers can join the platform:

#### 1. Invitation-Based Onboarding (Primary Method)

Admins invite developers by email:

1. **Admin invites developer:**
   ```bash
   # Via CLI
   ./server developer invite alice@example.com --name "Alice"
   
   # Or via Admin UI
   # Navigate to /admin/developers and click "Invite Developer"
   ```

2. **Developer receives invitation email** with a secure link (valid for 7 days)

3. **Developer accepts invitation:**
   - Click link in email
   - Set password and display name
   - Redirected to developer dashboard

4. **Developer can now:**
   - Create API keys
   - View usage statistics
   - Manage their keys

#### 2. GitHub OAuth (Optional)

Zero-friction onboarding for developers using GitHub authentication. This is an optional alternative to invitation-based onboarding.

**How it works:**

1. Developer clicks "Sign in with GitHub" on the developer portal
2. Redirected to GitHub for authorization
3. On approval, developer is:
   - **Auto-created** if new (email from GitHub profile)
   - **Linked** to existing account if email matches (and no GitHub ID conflict)
   - **Logged in** if already linked
3. When `GITHUB_ALLOWED_ORGS` is configured, the callback first checks the user's organizations. The developer account is looked up, linked, or created and a session cookie is issued only after an exact case-insensitive match to an allowed organization slug.

**Security:**
- CSRF protection via cryptographic state parameter
- Scope: `user:email` for email addresses; `read:org` is requested only when `GITHUB_ALLOWED_ORGS` is configured.
- Optional org restriction checks the paginated GitHub `/user/orgs` results. An organization API failure or a user with no matching organization is audited and redirected to `/dev/login?error=not_authorized` without issuing a session cookie. An empty or unset `GITHUB_ALLOWED_ORGS` preserves the existing unrestricted behavior.

**Setup Instructions:**

See [Deployment Docs: GitHub OAuth Setup](../deploy/github-oauth-setup.md) for server configuration.

### Developer Authentication

#### Email/Password Login

**Endpoint:** `POST /api/v1/dev/login`

**Request:**
```bash
curl -c dev-cookies.txt -X POST https://toronto.togather.foundation/api/v1/dev/login \
     -H "Content-Type: application/json" \
     -d '{
       "email": "alice@example.com",
       "password": "secure_password"
     }'
```

**Response:**
```json
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "expires_at": "2026-02-13T12:00:00Z",
  "developer": {
    "id": "uuid",
    "email": "alice@example.com",
    "name": "Alice"
  }
}
```

Sets the `dev_auth_token` HttpOnly cookie. The curl examples use the cookie jar saved at login.

#### GitHub OAuth Login

**Endpoints:**
- **Start flow:** `GET /auth/github`
- **Callback:** `GET /auth/github/callback`

**Flow:**

```bash
# 1. User clicks "Sign in with GitHub" on /dev/login
#    Browser redirects to:
GET /auth/github

# 2. Server generates state parameter and redirects to GitHub:
#    Location: https://github.com/login/oauth/authorize?client_id=...&redirect_uri=...&scope=user:email&state=...

# 3. User authorizes on GitHub

# 4. GitHub redirects back with code:
GET /auth/github/callback?code=abc123&state=xyz789

# 5. Server validates state, exchanges code for token, and fetches user profile
# 6. If GITHUB_ALLOWED_ORGS is configured, fetches all pages of /user/orgs
#    and requires an exact case-insensitive organization slug match

# 7. Auto-creation/matching logic (only after organization authorization):
#    - If github_id exists → log in
#    - If email exists without github_id → link account
#    - Otherwise → create new developer

# 8. Sets dev_auth_token cookie and redirects to /dev/dashboard
```

**Account Linking:**

If you have an existing email/password account:
1. Log in with GitHub using the same email address
2. Server automatically links your GitHub account
3. You can now log in with either method

**Organization Restrictions:**

Optionally restrict GitHub OAuth to members of specific organizations by setting `GITHUB_ALLOWED_ORGS=your-org,another-org`. Each configured slug must match a slug returned by GitHub, ignoring case. The callback checks every page of `/user/orgs` before looking up or creating a developer account. GitHub API failures and non-members are audited and redirected to `/dev/login?error=not_authorized`; no developer session cookie is issued. When unset or empty, organization checks are disabled and the existing behavior is preserved. With a configured list, OAuth requests `read:org` in addition to `user:email`.

**Security Features:**
- **CSRF protection**: Random state parameter stored in `oauth_state` cookie (5-min expiry)
- **Email verification**: Requires verified GitHub email
- **Account conflict detection**: Prevents linking if email already has different GitHub account
- **Secure cookies**: HttpOnly, Secure (production), SameSite=Lax

#### Developer JWT Claims

Developer JWTs are separate from admin JWTs and include:

```json
{
  "sub": "developer",
  "developer_id": "uuid",
  "email": "alice@example.com",
  "name": "Alice",
  "type": "developer",
  "session_version": 1,
  "iat": 1640000000,
  "exp": 1640086400,
  "iss": "https://toronto.togather.foundation"
}
```

**Note:** The `"type": "developer"` claim ensures developer JWTs cannot access admin endpoints and vice versa.

The server checks that the developer is active and that the token's `session_version` matches the account. Sessions issued before versioning require a fresh sign-in.

### Self-Service API Key Management

Developers can manage their API keys without admin intervention:

#### Create API Key

**Via Developer Portal:**
1. Log in to developer portal: `/dev/login`
2. Navigate to `/dev/api-keys`
3. Click "Create New Key"
4. Enter key name (e.g., "My Event Scraper")
5. Copy the key immediately (shown only once)

**Via API:**

```bash
curl -X POST https://toronto.togather.foundation/api/v1/dev/api-keys \
     -b dev-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"name": "My Event Scraper"}'
```

**Response:**
```json
{
  "id": "uuid",
  "name": "My Event Scraper",
  "prefix": "01KGJZ40",
  "key": "01KGJZ40ZG0WQ5SQKCKA6VEH79wKp8mN3vL9xR2qT4yB6nC5dE8fG",
  "role": "agent",
  "created_at": "2026-02-12T12:00:00Z"
}
```

**⚠️ IMPORTANT:** The `key` field is returned only once. Store it securely.

#### List API Keys

```bash
curl https://toronto.togather.foundation/api/v1/dev/api-keys \
     -b dev-cookies.txt
```

**Response:**
```json
{
  "items": [
    {
      "id": "uuid",
      "name": "My Event Scraper",
      "prefix": "01KGJZ40",
      "role": "agent",
      "is_active": true,
      "created_at": "2026-02-12T12:00:00Z",
      "last_used_at": "2026-02-12T15:30:00Z"
    }
  ],
  "max_keys": 5,
  "key_count": 1
}
```

**Note:** Full keys are never returned in list operations, only the prefix.

#### Revoke API Key

```bash
curl -X DELETE https://toronto.togather.foundation/api/v1/dev/api-keys/$KEY_ID \
     -b dev-cookies.txt
```

**Response:** 204 No Content

Keys are revoked immediately and cannot be reactivated.

### Key Limits

Each developer has a maximum number of API keys they can create (default: 5). This limit can be adjusted by admins on a per-developer basis.

If you reach your limit:
1. Revoke unused keys in the developer portal
2. Contact an admin to request a higher limit

### Admin Developer Management

Admins can manage developers through the CLI or admin UI:

```bash
# Invite a developer
./server developer invite alice@example.com --name "Alice"

# List all developers
./server developer list

# Deactivate a developer (revokes their sessions and keys)
./server developer deactivate <developer-id>
```

**Admin UI:** Navigate to `/admin/developers` to:
- View all developers and their API usage
- Invite new developers
- Adjust key limits
- Deactivate or reactivate accounts

Deactivation through the admin UI, admin API, or CLI revokes the developer's
sessions and API keys. The developer cannot create keys while the account is
inactive. After reactivation the developer must sign in again and create new
keys. Previously issued sessions and keys remain revoked.

### Developer Portal Routes

| Route | Description | Auth |
|-------|-------------|------|
| `/dev/login` | Login page | Public |
| `/dev/accept-invitation` | Accept invitation and set password | Public (token required) |
| `/dev/dashboard` | Usage overview | Developer JWT |
| `/dev/api-keys` | Key management | Developer JWT |

### Developer API Endpoints

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/dev/login` | Authenticate with email/password |
| POST | `/api/v1/dev/logout` | Clear session cookie |
| POST | `/api/v1/dev/accept-invitation` | Accept invitation |
| GET | `/api/v1/dev/api-keys` | List own API keys |
| POST | `/api/v1/dev/api-keys` | Create new API key |
| DELETE | `/api/v1/dev/api-keys/{id}` | Revoke own API key |

**Rate Limiting:** The [shared per-IP quota](#rate-limiting) applies to developer authentication endpoints.

---

## API Keys

API keys are the recommended authentication method for **long-lived integrations** like scrapers and batch jobs.

### Obtaining an API Key

**For Developers (Recommended):**

Use the self-service developer portal:

1. Request an invitation from an admin or contact [info@togather.foundation](mailto:info@togather.foundation)
2. Accept invitation via email link and set your password
3. Log in to the developer portal at `/dev/login`
4. Navigate to `/dev/api-keys` and create a new key
5. Copy the key immediately (shown only once)

See [Developer Self-Service](#developer-self-service) for detailed instructions.

**For Local Development:**

The easiest way to create an API key is using the CLI:

```bash
# Create an API key (automatically saves to .env file)
./server api-key create my-scraper-key

# Output:
# ✓ API key created successfully
# 
# Name:    my-scraper-key
# ID:      01KG5PE0V9TGJQADQ0QT1KJ2E9
# Key:     sel_live_abcdef1234567890...
# Role:    agent
# Created: 2026-02-01T12:00:00Z
# 
# ✓ API key saved to .env

# The key is automatically added to your .env file as:
# API_KEY=sel_live_abcdef1234567890...

# List all your API keys:
./server api-key list

# Revoke a key:
./server api-key revoke <id>
```

**For Production/Deployment:**

Contact the SEL administrator to request an API key. Provide:
- **Organization name**: Your organization or project name
- **Use case**: Description of what you'll be doing (e.g., "Scraping events from City Arts Calendar")
- **Expected volume**: Approximate requests per hour/day
- **Contact email**: For notifications about API changes

**Response**: You'll receive:
- **API Key**: `sel_live_abcdef1234567890...` (64-character string)
- **Role**: `agent` (or `admin` if appropriate)
- **Rate Limit**: [Shared per-IP quota](#rate-limiting)

**⚠️ IMPORTANT**: API keys are shown **only once** during creation. Store them securely (environment variables, secret manager).

### Using API Keys

Include your API key in the `Authorization` header with `Bearer` scheme:

```bash
curl -H "Authorization: Bearer sel_live_abcdef1234567890..." \
     -H "Content-Type: application/ld+json" \
     -X POST \
     https://toronto.togather.foundation/api/v1/events \
     -d @event.json
```

**Header Format**:
```
Authorization: Bearer <api_key>
```

### Federation-Bound Keys

Inbound federation sync (`POST /api/v1/federation/sync`) does not trust the
payload's `@id` host on its own. The authenticated API key must be **bound to a
federation node**, and the payload must originate from that same node.

Create a bound key with the admin API:

```bash
curl -X POST "$TOGATHER_BASE_URL/api/v1/admin/api-keys" \
  -H "Authorization: Bearer $ADMIN_JWT" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "peer-toronto",
    "federation_node_id": "01234567-89ab-cdef-0123-456789abcdef"
  }'
```

Or with the server CLI:

```bash
server api-key create peer-toronto --federation-node-id 01234567-89ab-cdef-0123-456789abcdef
```

The node must already exist in `federation_nodes`.

**What binding authorizes:** the key may submit events whose `@id` host matches
the bound node's `node_domain`, plus nested `location` / `organizer` objects
whose `@id` hosts match that same domain. The node must also be usable for
inbound sync: `federation_status: active`, `sync_enabled` true (the column
default; `NULL` means true), and `sync_direction` `bidirectional` or `pull_only`
(`NULL` means bidirectional). Trust level does not gate inbound sync.

**Unbound keys are rejected.** A key created without `federation_node_id`
receives `403 Forbidden` from the sync endpoint, as does a key posting an event
minted by another node, a nested `@id` belonging to another node, or a node that
is paused, blocked, pending, `sync_enabled: false`, or `push_only`. Rejections
use the RFC 7807 envelope and make no database changes.

> **Existing deployments:** keys created before node binding was introduced are
> unbound. Rebind them before federation sync will work again — either create a
> replacement key with `federation_node_id`/`--federation-node-id` and rotate it
> in, or update `api_keys.federation_node_id` for the existing row.

### API Key Security

**Best Practices:**

1. **Never commit keys to version control**
   - Use `.env` files (added to `.gitignore`)
   - Use environment variables or secret managers

2. **Store keys securely**
   ```bash
   # Good: Environment variable
   export SEL_API_KEY="sel_live_abcdef1234567890..."
   
   # Good: .env file (not committed)
   SEL_API_KEY=sel_live_abcdef1234567890...
   
   # Bad: Hardcoded in source
   api_key = "sel_live_abcdef1234567890..."  # DON'T DO THIS
   ```

3. **Rotate keys periodically**
   - Request new key from admin
   - Update all services to use new key
   - Notify admin to revoke old key

4. **Use separate keys per service**
   - Scraper A: `sel_live_abc...`
   - Scraper B: `sel_live_xyz...`
   - Easier to track usage and revoke if compromised

5. **Monitor for leaked keys**
   - Use GitHub secret scanning
   - Use tools like `truffleHog` or `gitleaks`

### Key Rotation

**When to rotate:**
- Every 6-12 months (best practice)
- If key is compromised or exposed
- When employee with access leaves
- Before public repository publication

**How to rotate:**

1. Request new key from admin
2. Deploy new key to production (dual-key period)
3. Monitor for errors (old key still works)
4. After 24-48 hours, notify admin to revoke old key
5. Remove old key from all systems

### Revoking Keys

**If your key is compromised:**

1. **Immediately contact admin** to revoke key
2. Stop all services using the key
3. Request new key
4. Review logs for unauthorized usage

---

## JWT Authentication

JWT (JSON Web Tokens) are used for **interactive sessions** like admin dashboards and web applications.

### Token Exchange (STS Pattern)

For automated admin access (AI agents, CI/CD pipelines, cron jobs), exchange an admin-role API key for a short-lived JWT:

**Endpoint:** `POST /api/v1/auth/token`

**Request:**
```bash
curl -X POST https://toronto.togather.foundation/api/v1/auth/token \
     -H "Authorization: Bearer $ADMIN_API_KEY"
```

**Response:**
```json
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "expires_at": "2026-06-08T22:00:00Z"
}
```

**Bot flow:**
```bash
# 1. Set your admin API key (created once with: server api-key create my-agent --role admin --expires-in-days 30)
ADMIN_API_KEY="01KTMK07RNET8F1VKXKJVT1V94secret"

# 2. Exchange for a short-lived JWT
TOKEN=$(curl -s -X POST -H "Authorization: Bearer $ADMIN_API_KEY" \
  "$BASE_URL/api/v1/auth/token" | jq -r '.token')

# 3. Use JWT for admin operations
curl -H "Authorization: Bearer $TOKEN" \
  "$BASE_URL/api/v1/admin/review-queue?status=pending"
```

**Security properties:**
- Admin API keys **must** have an expiry (enforced at creation via `--expires-in-days`)
- JWT lifetime: configurable via `AUTH_TOKEN_EXCHANGE_EXPIRY_MINUTES` (default 60 minutes) — shorter than admin login JWTs since agents can re-exchange freely
- JWT subject = API key name (auditable to which key requested the token)
- The [shared per-IP quota](#rate-limiting) applies before token exchange
- If an API key is revoked, all JWTs from it naturally expire within the configured window
- Admin routes remain unchanged (pure JWT validation, no middleware changes)

**CLI wrapper:**

```bash
# Exchange admin API key for JWT (uses TOGATHER_ADMIN_API_KEY + TOGATHER_BASE_URL env vars)
server token-exchange

# Or specify explicitly
server token-exchange --key "$ADMIN_API_KEY" --server "$BASE_URL"
```

**Zero-downtime key rotation:**

The STS token exchange pattern enables key rotation without any service disruption:

1. **Create a new admin API key** (e.g., 30-day expiry):
   ```bash
   server api-key create my-admin-v2 --role admin --expires-in-days 30
   ```

2. **Dual-key period** — both old and new keys work simultaneously via STS exchange:
   ```bash
   # Old key still works
   TOKEN_OLD=$(echo "$OLD_KEY" | server token-exchange)
   # New key also works
   TOKEN_NEW=$(echo "$NEW_KEY" | server token-exchange)
   ```

3. **Switch all consumers** to the new API key — no JWT changes needed, consumers just re-exchange

4. **Revoke the old key** once all consumers have migrated:
   ```bash
   server api-key revoke <old-key-id>
   ```

This is the recommended pattern over rotating `JWT_SECRET`, which would invalidate every token everywhere and require a restart.

### Obtaining a JWT

**For automation (recommended):** Use the [Token Exchange (STS Pattern)](#token-exchange-sts-pattern) to exchange an admin API key for a JWT. This avoids exposing credentials in scripts and enables zero-downtime key rotation.

**For interactive admin login:**

**Login Endpoint**: `POST /api/v1/admin/login`

**Request**:
```bash
curl -X POST https://toronto.togather.foundation/api/v1/auth/login \
     -H "Content-Type: application/json" \
     -d '{
       "username": "admin",
       "password": "secure_password"
     }'
```

**Response**:
```json
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "expires_at": "2025-08-15T20:00:00Z",
  "user": {
    "id": "2e9c2fd1-6b1b-4a5e-9d54-5a9f6e6c1f1a",
    "username": "admin",
    "email": "info@togather.foundation",
    "role": "admin"
  }
}
```

### JWT Claims

The JWT contains these claims:

```json
{
  "sub": "admin",                 // Username
  "email": "info@togather.foundation",   // User email
  "role": "admin",                // Role (admin)
  "iat": 1640000000,              // Issued at (Unix timestamp)
  "exp": 1640003600,              // Expires at (Unix timestamp)
  "iss": "https://toronto.togather.foundation"  // Issuer
}
```

### Using JWT Tokens

Include JWT in the `Authorization` header:

```bash
curl -H "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..." \
     -X GET \
     https://toronto.togather.foundation/api/v1/admin/events/pending
```

### Token Expiration

**Token Lifetime**: 24 hours (configurable via `JWT_EXPIRY_HOURS`)

When a token expires, re-authenticate with `POST /api/v1/admin/login`.

---

## Rate Limiting

The REST server checks a shared token bucket per client IP before validating
API keys, JWTs, or session cookies. A client IP is taken from the connection or
from a forwarding header when the connection comes from a configured trusted
proxy. Anonymous, authenticated, and unsuccessful authentication requests from
that IP share its budget. The default capacity is 60 tokens, with continuous
refill at 60 tokens per minute. Operators can change both with
`RATE_LIMIT_PUBLIC`. A value of `0` disables the bucket.

### Rate Limit Headers

Metered REST responses show the bucket's capacity, whole tokens left immediately
after the decision, and the estimated Unix timestamp for a full refill assuming
no more requests. An unmetered response omits these headers.

```http
X-RateLimit-Limit: 60
X-RateLimit-Remaining: 59
X-RateLimit-Reset: 1800000001
```

### Rate Limit Exceeded

An exhausted bucket returns a `429 Too Many Requests` response with content type
`application/problem+json`:

```json
{
  "type": "https://sel.events/problems/rate-limit-exceeded",
  "title": "Rate limit exceeded",
  "status": 429,
  "detail": "The request quota is exhausted. Retry after the delay in the Retry-After header.",
  "instance": "/api/v1/events"
}
```

`Retry-After` gives the number of whole seconds to wait for the next token.
Browser clients can read the quota and retry headers when their origin is
allowed by CORS.

### Handling Rate Limits

**Best Practices:**

1. **Monitor headers** and slow down before hitting limit
   ```python
   import time
   import requests
   
   def api_call(url, headers):
       response = requests.get(url, headers=headers)
       
       remaining = response.headers.get('X-RateLimit-Remaining')
       if remaining is not None and int(remaining) < 10:
           # Approaching limit, wait before next call
           time.sleep(2)
       
       return response
   ```

2. **Implement exponential backoff** on 429 errors
   ```python
   import time
   
   def api_call_with_retry(url, headers, max_retries=3):
       for attempt in range(max_retries):
           response = requests.get(url, headers=headers)
           
           if response.status_code == 429:
               retry_after = int(response.headers.get('Retry-After', 60))
               wait_time = retry_after * (2 ** attempt)  # Exponential backoff
               print(f"Rate limited. Waiting {wait_time}s...")
               time.sleep(wait_time)
               continue
           
           return response
       
       raise Exception("Max retries exceeded")
   ```

3. **Batch operations** to reduce request count (not available)
   ```bash
   # Instead of 100 individual POSTs
   curl -X POST /api/v1/events -d @event1.json
   curl -X POST /api/v1/events -d @event2.json
   # ... (98 more)
   
    # Use throttling and idempotency keys for safe retries
   ```

4. **Cache responses** when appropriate
   - Cache event lists for 5-10 minutes
   - Cache event details for 1 hour
   - Use ETags for conditional requests

### Requesting Higher Limits

If your use case requires higher limits:

1. **Contact admin** with justification
2. Provide:
   - **Current usage**: Requests per day/hour
   - **Projected growth**: Expected increase
   - **Use case**: Why higher limit is needed
   - **Optimization efforts**: What you've done to minimize requests
3. Admin may upgrade your tier or provide custom limit

---

## Making Authenticated Requests

### cURL Examples

**Create Event (API Key)**:

```bash
curl -X POST https://toronto.togather.foundation/api/v1/events \
     -H "Authorization: Bearer $SEL_API_KEY" \
     -H "Content-Type: application/ld+json" \
     -d '{
       "name": "Jazz in the Park",
       "startDate": "2025-08-15T19:00:00-04:00",
       "location": {
         "name": "Centennial Park",
         "addressLocality": "Toronto",
         "addressRegion": "ON"
       }
     }'
```

**Get Pending Events (JWT)**:

```bash
curl -X GET https://toronto.togather.foundation/api/v1/admin/events/pending \
     -H "Authorization: Bearer $JWT_TOKEN"
```

### Python Examples

**Using requests library**:

```python
import requests
import os

API_KEY = os.environ['SEL_API_KEY']
BASE_URL = 'https://toronto.togather.foundation/api/v1'

headers = {
    'Authorization': f'Bearer {API_KEY}',
    'Content-Type': 'application/ld+json'
}

# Create event
event = {
    'name': 'Jazz in the Park',
    'startDate': '2025-08-15T19:00:00-04:00',
    'location': {
        'name': 'Centennial Park',
        'addressLocality': 'Toronto',
        'addressRegion': 'ON'
    }
}

response = requests.post(f'{BASE_URL}/events', json=event, headers=headers)

if response.status_code == 201:
    event_data = response.json()
    print(f"Created event: {event_data['@id']}")
else:
    print(f"Error: {response.status_code}")
    print(response.json())
```

### JavaScript Examples

**Using fetch**:

```javascript
const API_KEY = process.env.SEL_API_KEY;
const BASE_URL = 'https://toronto.togather.foundation/api/v1';

async function createEvent(event) {
  const response = await fetch(`${BASE_URL}/events`, {
    method: 'POST',
    headers: {
      'Authorization': `Bearer ${API_KEY}`,
      'Content-Type': 'application/ld+json'
    },
    body: JSON.stringify(event)
  });
  
  if (!response.ok) {
    const error = await response.json();
    throw new Error(`API error: ${error.detail}`);
  }
  
  return response.json();
}

// Usage
const event = {
  name: 'Jazz in the Park',
  startDate: '2025-08-15T19:00:00-04:00',
  location: {
    name: 'Centennial Park',
    addressLocality: 'Toronto',
    addressRegion: 'ON'
  }
};

createEvent(event)
  .then(data => console.log('Created:', data['@id']))
  .catch(err => console.error('Error:', err.message));
```

### Go Examples

**Using net/http**:

```go
package main

import (
    "bytes"
    "encoding/json"
    "fmt"
    "net/http"
    "os"
)

func main() {
    apiKey := os.Getenv("SEL_API_KEY")
    baseURL := "https://toronto.togather.foundation/api/v1"
    
    event := map[string]interface{}{
        "name":      "Jazz in the Park",
        "startDate": "2025-08-15T19:00:00-04:00",
        "location": map[string]string{
            "name":            "Centennial Park",
            "addressLocality": "Toronto",
            "addressRegion":   "ON",
        },
    }
    
    body, _ := json.Marshal(event)
    
    req, _ := http.NewRequest("POST", baseURL+"/events", bytes.NewReader(body))
    req.Header.Set("Authorization", "Bearer "+apiKey)
    req.Header.Set("Content-Type", "application/ld+json")
    
    client := &http.Client{}
    resp, err := client.Do(req)
    if err != nil {
        panic(err)
    }
    defer resp.Body.Close()
    
    if resp.StatusCode == 201 {
        var result map[string]interface{}
        json.NewDecoder(resp.Body).Decode(&result)
        fmt.Println("Created event:", result["@id"])
    } else {
        fmt.Println("Error:", resp.Status)
    }
}
```

---

## Error Handling

### Authentication Errors

**401 Unauthorized** - Missing or invalid credentials:

```json
{
  "type": "https://sel.events/problems/unauthorized",
  "title": "Unauthorized",
  "status": 401,
  "detail": "Missing or invalid authentication credentials",
  "instance": "/api/v1/events"
}
```

**Causes:**
- Missing `Authorization` header
- Invalid API key format
- Expired JWT token
- Revoked API key

**403 Forbidden** - Insufficient permissions:

```json
{
  "type": "https://sel.events/problems/forbidden",
  "title": "Forbidden",
  "status": 403,
  "detail": "Insufficient permissions to access this resource. Required role: admin",
  "instance": "/api/v1/admin/events/pending"
}
```

**Causes:**
- Role doesn't have permission for endpoint
- API key associated with wrong role
- Token role claim doesn't match requirement
- Non-admin API key used at `/api/v1/auth/token`

### Handling 401 Errors

**API Key**:
```python
def api_call(url):
    response = requests.get(url, headers={'Authorization': f'Bearer {API_KEY}'})
    
    if response.status_code == 401:
        # API key invalid or revoked
        print("ERROR: API key is invalid. Please contact admin for new key.")
        sys.exit(1)
    
    return response
```

**JWT**:
```javascript
async function apiCall(url) {
  let response = await fetch(url, {
    headers: { 'Authorization': `Bearer ${accessToken}` }
  });
  
  if (response.status === 401) {
    // Try refresh
    const refreshed = await refreshToken();
    if (refreshed) {
      // Retry with new token
      response = await fetch(url, {
        headers: { 'Authorization': `Bearer ${accessToken}` }
      });
    } else {
      // Redirect to login
      window.location.href = '/login';
    }
  }
  
  return response;
}
```

---

## Security Best Practices

### API Key Security

1. **Never expose keys in client-side code**
   ```javascript
   // BAD: Key visible in browser
   const API_KEY = 'sel_live_abcdef1234...';
   fetch('/api/events', { headers: { 'Authorization': `Bearer ${API_KEY}` }});
   
   // GOOD: Proxy through your backend
   fetch('/api/my-backend/events');  // Backend adds API key
   ```

2. **Use environment variables**
   ```bash
   # .env (not committed)
   SEL_API_KEY=sel_live_abcdef1234...
   
   # Load in app
   python:
     api_key = os.environ['SEL_API_KEY']
   
   node.js:
     const apiKey = process.env.SEL_API_KEY;
   
   go:
     apiKey := os.Getenv("SEL_API_KEY")
   ```

3. **Use secret managers in production**
   - AWS Secrets Manager
   - HashiCorp Vault
   - Google Cloud Secret Manager
   - Azure Key Vault

### Network Security

1. **Always use HTTPS**
   - SEL API enforces HTTPS in production
   - Never send credentials over HTTP

2. **Validate TLS certificates**
   ```python
   # Good: Verify certificates (default)
   response = requests.get(url, verify=True)
   
   # Bad: Disable verification (NEVER do this)
   response = requests.get(url, verify=False)
   ```

3. **Use firewall rules**
   - Whitelist SEL API domains
   - Block unexpected outbound connections

### Token Storage

**Web Applications**:
- ✅ Use HttpOnly cookies for tokens (prevents XSS)
- ✅ Use secure session storage
- ❌ Don't store tokens in localStorage (XSS vulnerable)
- ❌ Don't store tokens in sessionStorage (XSS vulnerable)

**Mobile Applications**:
- ✅ Use platform keychain (iOS Keychain, Android Keystore)
- ❌ Don't store tokens in app preferences (easily accessible)

**Server Applications**:
- ✅ Use environment variables or secret managers
- ✅ Use encrypted configuration files
- ❌ Don't hardcode in source code

---

## Troubleshooting

### "Invalid API Key" Error

**Symptoms**: 401 error with "Invalid authentication credentials"

**Checks**:
1. Verify key format: `sel_live_...` (64 chars)
2. Check for extra whitespace (trim key)
3. Ensure header format: `Authorization: Bearer <key>`
4. Verify key hasn't been revoked (contact admin)

**Test**:
```bash
# Test key validity
curl -H "Authorization: Bearer $SEL_API_KEY" \
     https://toronto.togather.foundation/api/v1/events?limit=1
```

### "Rate Limit Exceeded" Error

**Symptoms**: 429 error, `Retry-After` header present

**Solutions**:
1. Implement exponential backoff
2. Reduce request frequency
3. Use batch endpoints where available
4. Coordinate pacing with other callers that share your client IP

**Example Fix**:
```python
# Before: Rapid requests
for event in events:
    create_event(event)  # Hits rate limit

# After: Batched with delay
batch_size = 50
for i in range(0, len(events), batch_size):
    batch = events[i:i+batch_size]
    create_events_batch(batch)
    time.sleep(5)  # 5-second delay between batches
```

### "Forbidden" Error on Admin Endpoint

**Symptoms**: 403 error when accessing `/api/v1/admin/*`

**Cause**: API key associated with `agent` role, but endpoint requires `admin` role

**Solution**: Contact admin to upgrade role or use separate admin account

### JWT Token Expired

**Symptoms**: 401 error with "Token expired" detail

**Solution**: Re-authenticate via `POST /api/v1/admin/login` and replace the token

---

## Quick Reference

### Authentication Header Formats

```bash
# API Key
Authorization: Bearer sel_live_abcdef1234567890...

# JWT
Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
```

### Common Response Codes

| Code | Meaning | Action |
|------|---------|--------|
| 200 | OK | Success |
| 201 | Created | Resource created successfully |
| 400 | Bad Request | Fix request payload |
| 401 | Unauthorized | Check authentication credentials |
| 403 | Forbidden | Insufficient permissions |
| 429 | Rate Limited | Wait and retry (see `Retry-After` header) |
| 500 | Server Error | Retry with exponential backoff |

### Rate Limits

See the [shared per-IP quota](#rate-limiting) for how authorized requests are metered.

### Token Exchange Reference

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/auth/token` | Exchange admin API key for short-lived JWT |

---

**Next Steps:**
- [api-guide.md](api-guide.md) - Complete API endpoint reference
- [building-scrapers.md](building-scrapers.md) - Building scrapers that submit to the SEL API
- [../contributors/security.md](../contributors/security.md) - Security architecture

**Document Version**: 0.1.0  
**Last Updated**: 2026-01-27  
**Maintenance**: Update when authentication mechanisms change or new roles are added
