# API cookbook

Copy-paste `curl` for every route. The API is read-only and needs no
authentication. [`GET /openapi.json`](#get-openapijson) has the full response
schemas; a test fails if a route is missing from this page.

Start a local instance with `docker compose up --build` or `make devstack`, then:

```bash
BASE=http://localhost:8080
```

The public demo, `BASE=https://tuitio-backend-tbke.onrender.com`, also works. Its
first request after an idle period can take up to a minute.

Examples that take an address or grant id use these, so set them to rows that
exist in your instance:

```bash
INSTITUTION=$(curl -s "$BASE/api/institutions?limit=1" | jq -r '.items[0].address')
GRANT=$(curl -s "$BASE/api/grants?limit=1" | jq -r '.items[0].grant_id')
```

`jq` is optional elsewhere; it only formats and extracts.

## Contents

- [Conventions](#conventions): [errors](#errors), [pagination](#pagination), [conditional requests](#conditional-requests)
- [Service](#service) · [Institutions](#institutions) · [Grants](#grants) · [Activity](#activity) · [Protocol and indexer](#protocol-and-indexer)

## Conventions

### Errors

Handler errors are JSON with an `error` message: `400` for a bad parameter,
`404` for a missing row, `503` when a dependency is unavailable.

```bash
curl -s "$BASE/api/grants/abc"
# {"error":"grant id must be a non-negative integer"}
```

Every response has an `X-Request-Id` header that matches the server logs. Send
your own to correlate a call:

```bash
curl -si -H 'X-Request-Id: my-trace-1' "$BASE/api/stats" | grep -i x-request-id
```

### Pagination

`/api/institutions`, `/api/grants` and `/api/activity` return
`{"items": [...], "next_cursor": "..."}`, newest first.

| Parameter | Meaning |
|---|---|
| `limit` | page size, default `50`. Values outside 1–200 are clamped; a non-integer is a `400` |
| `cursor` | the previous page's `next_cursor`. Treat it as opaque; a malformed one is a `400` |

An empty `next_cursor` means the last page. `items` is `null`, not `[]`, when
nothing matches. Repeat any filters with each cursor.

```bash
CURSOR=$(curl -s "$BASE/api/grants?limit=2" | jq -r .next_cursor)
curl -s "$BASE/api/grants?limit=2&cursor=$CURSOR"
```

Walk every page:

```bash
CURSOR=
while :; do
  PAGE=$(curl -fsS "$BASE/api/grants?limit=100&cursor=$CURSOR") || break
  printf '%s\n' "$PAGE" | jq -c '.items[]?'
  CURSOR=$(printf '%s\n' "$PAGE" | jq -r .next_cursor)
  [ -n "$CURSOR" ] || break
done
```

### Conditional requests

Successful `GET /api/*` responses carry an `ETag` and
`Cache-Control: public, max-age=5` (set by `CACHE_MAX_AGE`). Send the tag back in
`If-None-Match` to get an empty `304` while the data is unchanged:

```bash
ETAG=$(curl -si "$BASE/api/stats" | tr -d '\r' | awk 'tolower($1) == "etag:" { $1 = ""; print substr($0, 2) }')
curl -s -o /dev/null -w '%{http_code}\n' -H "If-None-Match: $ETAG" "$BASE/api/stats"
# 304
```

`/api/indexer` and `/healthz` are `no-store`, and `/api/activity/stream` is
never cached, so none of them has an `ETag`.

## Service

### `GET /`

Service descriptor listing every endpoint.

```bash
curl -s "$BASE/"
```

### `GET /healthz`

Liveness: `200` when the process is up and the database is reachable, otherwise `503`.

```bash
curl -s "$BASE/healthz"
# {"status":"ok"}
```

### `GET /readyz`

Readiness: also requires a recent indexer sync. A `503` body includes a `reason`.

```bash
curl -s "$BASE/readyz"
# {"lag_ledgers":0,"stale_seconds":5,"status":"ready"}
```

### `GET /metrics`

Prometheus metrics in text format.

```bash
curl -s "$BASE/metrics"
```

### `GET /openapi.json`

OpenAPI 3.1 description of the API.

```bash
curl -s "$BASE/openapi.json" | jq '.paths | keys'
```

## Institutions

### `GET /api/institutions`

Registered institutions. Parameters: `limit`, `cursor`.

```bash
curl -s "$BASE/api/institutions?limit=10"
```

### `GET /api/institutions/{address}`

One institution, or `404`.

```bash
curl -s "$BASE/api/institutions/$INSTITUTION"
```

### `GET /api/institutions/{address}/stats`

Grant and term totals for one institution, or `404`.

```bash
curl -s "$BASE/api/institutions/$INSTITUTION/stats"
```

## Grants

### `GET /api/grants`

| Parameter | Meaning |
|---|---|
| `sponsor` | exact sponsor address |
| `institution` | exact institution address |
| `status` | grant status, e.g. `active` |
| `limit`, `cursor` | see [pagination](#pagination) |

Filters combine with AND.

```bash
curl -s "$BASE/api/grants?institution=$INSTITUTION&status=active&limit=10"
```

### `GET /api/grants/due`

Settlement queue: terms that can be released. Not cursor-paginated.

| Parameter | Meaning |
|---|---|
| `as_of` | unix seconds to evaluate against, default now. The response echoes it |
| `limit` | as in [pagination](#pagination) |

```bash
curl -s "$BASE/api/grants/due?limit=20"

# What will be due a week from now
curl -s "$BASE/api/grants/due?as_of=$(( $(date +%s) + 7 * 86400 ))"
```

### `GET /api/grants/{id}`

One grant with its escrowed amount, or `404`.

```bash
curl -s "$BASE/api/grants/$GRANT"
```

### `GET /api/grants/{id}/terms`

Every term of a grant, as a bare array.

```bash
curl -s "$BASE/api/grants/$GRANT/terms"
```

## Activity

### `GET /api/activity`

Audit feed of decoded contract events.

| Parameter | Meaning |
|---|---|
| `contract` | exact address of the emitting contract |
| `event` | exact event type, listed below |
| `from_ledger` | first ledger to include |
| `to_ledger` | last ledger to include |
| `limit`, `cursor` | see [pagination](#pagination) |

Filters combine with AND. An unknown contract or event returns an empty page. A
negative or non-integer ledger, or `from_ledger` above `to_ledger`, is a `400`.

Registry events: `institution_registered`, `institution_verified`,
`institution_suspended`, `payout_updated`. Escrow events: `grant_created`,
`term_attested`, `term_released`, `term_disputed`, `dispute_resolved`,
`term_refunded`, `grant_cancelled`, `grant_completed`.

```bash
# Latest events
curl -s "$BASE/api/activity?limit=20"

# Grants created through one contract (testnet escrow)
ESCROW=CDPGTHO2O7LTURTJF7L7ZZZTZCXPNABAPGVRDMBYIJ737R6O3DOPWJ34
curl -s "$BASE/api/activity?contract=$ESCROW&event=grant_created"

# A ledger range, both ends included
curl -s "$BASE/api/activity?from_ledger=6000000&to_ledger=6100000"

# Next page of a filtered feed: same filters plus the cursor
CURSOR=$(curl -s "$BASE/api/activity?event=grant_created&limit=1" | jq -r .next_cursor)
curl -s "$BASE/api/activity?event=grant_created&limit=1&cursor=$CURSOR"
```

### `GET /api/activity/stream`

Live events over Server-Sent Events. `-N` turns off curl's buffering; press
Ctrl-C to stop.

```bash
curl -N "$BASE/api/activity/stream"
# : connected
#
# data: {"ledger":...,"tx_hash":"...","contract":"...","event":"grant_created","payload":{...},"seen_at":"..."}
```

Each `data:` frame has the same shape as an item from `GET /api/activity`. The
stream takes no filters and does not replay missed events, so after a reconnect
catch up with `GET /api/activity?from_ledger=<last ledger seen>`. It returns
`503` where no live broker is attached, which includes `cmd/devstack`.

## Protocol and indexer

### `GET /api/stats`

Protocol-wide counters.

```bash
curl -s "$BASE/api/stats"
```

### `GET /api/indexer`

Indexing progress, lag, skipped history and the last reconciliation.

```bash
curl -s "$BASE/api/indexer"
```
