# Peasant Village - Backend

Go API server for the Peasant Village.

## Prerequisites

The backend's wire contract comes from the **public** Go module
`github.com/peasant-labs/schema` (pinned in `backend/go.mod`). It is fetched over the
standard module proxy, so local development and Docker builds need **no** GitHub
token, `GOPRIVATE`, or git `insteadOf` remap. A contract change is a `go.mod`
re-pin to a new schema module tag - never a re-vendor.

Railway supplies `RAILWAY_GIT_COMMIT_SHA` automatically to GitHub-triggered builds.
Local production builds pass the same value explicitly with
`--build-arg RAILWAY_GIT_COMMIT_SHA=$(git rev-parse HEAD)`. The Dockerfile requires
a full 40-character lowercase revision, prints it during the build, records it in
the standard `org.opencontainers.image.revision` label, and exposes it as the
non-secret runtime value `VILLAGE_BUILD_REVISION`. From the repository root,
`scripts/verify-production-artifacts.sh` builds both production images and checks
their labels, runtime revisions, and real image commands.

## Development

From the repo root, start the persistent, worktree-isolated encrypted backend for
interactive development with:

```sh
make backend-dev
make backend-dev-seed  # optional sample data
```

This starts PostgreSQL, RustFS, bucket initialization, and the Air-reloading API,
generating and reusing local-only keys so encrypted rows survive restarts. It
needs Docker Compose and common Git/curl/OpenSSL shell tooling, not Nix. Use
`make backend-dev-down` to preserve data or `make backend-dev-reset CONFIRM=1`
to remove only this worktree's namespace, volumes, and generated keys. An
existing local stack upgraded from MinIO needs a data transition first; see the
root README section on upgrading an existing local stack.

Run the separate disposable integration proof with:

```sh
make backend-encrypted-test
```

The proof uses Nix, a unique-per-invocation disposable Compose namespace, and real PostgreSQL/RustFS,
initializes the bucket, applies every registered migration, rejects integration skips, and
cleans up only resources it created after proving the namespace had no running
or stopped containers, volumes, or networks. Caller overrides are also checked
and never reused. See the root README for ports, retention, recovery, and
test-only key custody. The canonical security design is
[`../docs/transcript-storage-security.md`](../docs/transcript-storage-security.md).

To run the full backend and frontend together:

```sh
make dev
```

To run only the backend (requires Postgres and RustFS running):

```sh
go run ./cmd/server
```

The server starts at `http://localhost:8080`. Database migrations are applied automatically on startup.

## Configuration

The server reads `.env` from the project root (`../.env` relative to `backend/`). See `.env.example` for all variables, and [`../docs/environment.md`](../docs/environment.md) for the required/optional breakdown and how to obtain each value.

Key environment variables:

| Variable | Description |
| --- | --- |
| `DATABASE_URL` | Postgres connection string |
| `POOL_MAX_CONNS` | Max DB connection-pool size (optional). Default `max(10, 2×NumCPU)`. PostgreSQL advisory locks belong to a physical session, so a locked publish keeps one connection across its source probe, preflight, S3 upload, and short persistence transactions; no database transaction spans S3. A pool of one safely serializes publishes, while larger pools absorb concurrent transcript/annotation publishes from a client running `--concurrency N`. Precedence: `POOL_MAX_CONNS` > a `pool_max_conns` set directly in `DATABASE_URL` > the built-in default. |
| `CONTRIBUTION_SNAPSHOT_TIMEOUT` | Longest one contribution snapshot read may run (optional Go duration). Default `15s`; over it the read returns `503` `snapshot_timeout`. |
| `CONTRIBUTION_SNAPSHOT_MAX_CONCURRENT` | How many contribution snapshots run at once across viewers (optional positive integer). Default `max(1, min(4, POOL_MAX_CONNS/4))`; when none frees up within 2 seconds the read returns `503` `snapshot_busy`. |
| `S3_ENDPOINT` | RustFS/S3 endpoint |
| `S3_BUCKET` | Bucket for transcript files |
| `S3_ACCESS_KEY` | S3 access key |
| `S3_SECRET_KEY` | S3 secret key |
| `TRANSCRIPT_KEK_ACTIVE_VERSION` | Positive active environment KEK version for encrypted body operations |
| `TRANSCRIPT_KEK_KEYRING` | JSON map of positive versions to base64-encoded 32-byte KEKs; no fallback exists |
| `GITHUB_CLIENT_ID` | GitHub OAuth app client ID |
| `GITHUB_CLIENT_SECRET` | GitHub OAuth app client secret |
| `GITHUB_APP_ID` | GitHub App ID for collective repo linking and pull request prompts (optional; feature disabled when empty) |
| `GITHUB_APP_PRIVATE_KEY` | GitHub App PEM private key (optional; needs Contents + Metadata read, Pull requests + Checks read/write) |
| `GITHUB_APP_WEBHOOK_SECRET` | Verifies inbound GitHub App webhook deliveries by HMAC (optional; webhook route returns 501 when empty) |
| `EMAIL_PROVIDER_API_KEY` | Resend API key for notification-address verification and invitation emails (optional; email is off unless all three `EMAIL_*` variables are set) |
| `EMAIL_FROM` | Sender of Village's emails, for example `village <village@your-domain>` (optional) |
| `EMAIL_LINK_SIGNING_KEY` | Signs the one-click unsubscribe link, 32+ characters (optional) |
| `SCRY_URL` / `SCRY_SHARED_SECRET` | Integrity-check service and its shared secret (optional; the check is off unless both are set; see [`docs/environment.md`](../docs/environment.md)) |
| `JWT_SECRET` | Secret for signing JWTs |
| `PORT` | Server port (default 8080) |
| `FRONTEND_URL` | Frontend origin for CORS |

Pending encrypted content identities are repaired explicitly with
`server -backfill-content-identity`. This mode processes all pending rows and exits without a listener.
Its authority and identity invariants are canonical in
[`../docs/transcript-storage-security.md`](../docs/transcript-storage-security.md),
with operator procedure in
[`../docs/transcript-encryption-operations.md`](../docs/transcript-encryption-operations.md).
For production provisioning and secret mapping, use the
[`Railway PostgreSQL and Cloudflare R2 activation runbook`](../docs/railway-cloudflare-r2-activation.md).

Stored transcripts that still hold text of a private key are counted with
`server -count-private-keys`. Some versions of Peasant replaced only the BEGIN
line of a key with `<PRIVATE_KEY>`, and the publish scan looks for that line. The
command reads the current content of every transcript, subagents included, and
counts one when key text stands directly after `<PRIVATE_KEY>` or a BEGIN line, or
directly before an END line. It writes nothing: it reads the database in
read-only transactions, it only reads from object storage, and it applies no
migration. It needs `DATABASE_URL`, the `S3_*` settings and the
`TRANSCRIPT_KEK_*` settings. Its lines hold numbers, a fixed note and the address,
port and name of the database it is connected to, and no content, id, title or
owner.

- `private_key_count_complete` appears only when every transcript was checked. The
  numbers are those of the library at the end of the run: `transcripts`,
  `checked`, `with_key_text_public`, `with_key_text_shared`,
  `with_key_text_private` and `owners_with_key_text`, the number of accounts.
- `private_key_count_incomplete` and a nonzero exit mean that the numbers are too
  low. `not_checked` says by how many, and `not_checked_<reason>` why:
  `content_unavailable`, `too_large`, `object_missing`, `storage_failed`,
  `damaged`, `no_data_key` or `not_reached`.
- It reads one transcript at a time and then pauses as long as the read took, at
  least 0.1 and at most 10 seconds. It needs up to about 320 MB of memory for a
  transcript of 128 MB, and passes over larger ones. A few thousand transcripts of
  about 1 MB take 10 to 20 minutes, and each one of 128 MB adds about 10 seconds.
  It prints progress every 15 seconds.
- Ctrl-C stops it at any time. It keeps nothing, so a new run starts from the
  beginning.
- It is a count, not a proof. It cannot tell a made-up key in code or
  documentation from a real one, so each line says `may include example keys`. A
  long random identifier alone on the line after `<PRIVATE_KEY>` counts too.
- It does not count:
  - the private part of a PuTTY file, which has no BEGIN or END line;
  - a key whose text does not stand directly beside one of its markers, for
    example with a notice or a changed line between them;
  - a key that shows fewer than 20 characters in a row beside a marker;
  - a key on one line with header lines such as `Proc-Type`, when its END line is
    missing;
  - a key on one line with HTML tags between its parts;
  - a key that is encoded once more as a whole, for example in base64;
  - titles and annotations, which are not part of the content.

On Railway there are two ways to run it. Do not change the start command of the
backend service for either: the site would stop serving.

- **Inside the serving container**, once a build with the command is deployed. It
  shares the memory of the site, so check first that 400 MB are free. The lines
  appear in your terminal
  ([`railway ssh`](https://docs.railway.com/cli/ssh)):

  ```sh
  railway ssh --service '<BACKEND_SERVICE>' --environment '<ENVIRONMENT>' -- /server -count-private-keys
  ```

- **In a service of its own**, which does not touch the site or its memory and
  also works with a branch that is not merged. Keep to this order. A service with
  the repository and the settings but without the start command is a second site,
  and with the default restart policy an incomplete run starts again up to ten
  times.
  1. Create an [empty service](https://docs.railway.com/services). Give it no
     domain.
  2. Set its [start command](https://docs.railway.com/deployments/start-command)
     to `/server -count-private-keys` and its
     [restart policy](https://docs.railway.com/deployments/restart-policy) to
     **Never**. Apply both and check that the service shows them.
  3. Only then add the settings named above, for example as
     [reference variables](https://docs.railway.com/variables), and connect this
     repository with the branch and the root directory of the backend service.
  4. Read the lines in its deployment logs.
  5. Delete the service. It holds the keys that decrypt every transcript.

Historical transcript titles are repaired explicitly with
`server -backfill-titles=dry-run` or `server -backfill-titles=apply`. Both
process every stored transcript row and exit without a listener; only `apply`
writes. To run a title backfill after a `github.com/peasant-labs/redact`
version bump:

1. Deploy the server build that carries the new `redact` module version.
2. Run `server -backfill-titles=dry-run`. Read the `title_backfill_complete`
   log line's `scanned`, `unchanged`, `would_update`, `derived`, `sanitized`,
   and `failed` keys. No row changes.
3. If the counts look right, run `server -backfill-titles=apply` with the same
   deployed build. Read the same `title_backfill_complete` log line's
   `updated` and `failed` keys; a failed row is left unchanged and safe to
   retry after the underlying dependency or content is repaired (see the
   row-level warn/error log for the failing stage; it never logs raw
   transcript content).

Historical transcript session origins are reclassified explicitly with
`server -backfill-origins=dry-run` or `server -backfill-origins=apply`. Both
process every stored transcript row and exit without a listener; only `apply`
writes. Rows published before the origin column existed carry the fail-safe
`unknown` value, which is listed exactly like a user session, so running this
is what moves agent-driven sessions into the collapsed discovery group:

1. Deploy the server build that carries the session-origin column.
2. Run `server -backfill-origins=dry-run`. Read the `origin_backfill_complete`
   log line's `scanned`, `unchanged`, `would_update`, and `failed` keys. No row
   changes.
3. If the counts look right, run `server -backfill-origins=apply` with the same
   deployed build. Read the same `origin_backfill_complete` log line's
   `updated` and `failed` keys. A failed row is left unchanged, stays fully
   visible, and is safe to retry after the underlying dependency or content is
   repaired (see the row-level error log for the failing stage; it never logs
   raw transcript content).

Rerunning `apply` is idempotent: a row whose stored origin already equals the
freshly classified one is counted as `unchanged` and not written.

## Key Directories

```
├── cmd/server/            # Entrypoint (main.go)
├── internal/
│   ├── config/            # Env config loading (godotenv)
│   ├── database/
│   │   ├── migrations/    # SQL migrations (embedded, auto-applied)
│   │   ├── queries/       # SQLC query definitions
│   │   └── sqlc/          # Generated code (do not edit)
│   ├── handler/           # HTTP handlers (transcripts, groups, auth, tags)
│   ├── scanner/           # Secret scanning safety net
│   └── storage/           # S3 client
└── sqlc.yaml              # SQLC config
```

## Database

> **Invariants reference:** [`../docs/database-invariants.md`](../docs/database-invariants.md)
> - migrations rules, the governance/licensing data model, the audit triggers,
> and the `app.*` GUCs (`app.actor_id` fail-closed actor attribution,
> `app.audit_maintenance` append-only escape). Read it before touching
> migrations, triggers, or anything writing to `transcripts`.
> Storage encryption and cross-system invariants are canonical in
> [`../docs/transcript-storage-security.md`](../docs/transcript-storage-security.md).

Migrations live in `internal/database/migrations/` and are applied automatically when the server starts. To add a new migration:

1. Create `internal/database/migrations/NNN_description.up.sql`
2. Add an entry to the `migrations` slice in `internal/database/migrate.go`
3. Update queries in `internal/database/queries/`
4. Run `make sqlc` to regenerate Go types

## API

All endpoints are under `/api/v1`. Authentication uses session cookies (web) or API keys (CLI).

Key endpoints:

- `POST /api/v1/transcripts/publish` - publish a transcript (multipart: `metadata` JSON + `transcript_file`)
- `GET /api/v1/transcripts` - list/search transcripts (params: `q`, `tags`, `provider`, `owner`, `project`, `repo`, `sort`, `page`, `limit`)
- `GET /api/v1/transcripts/:id` - transcript detail
- `GET /api/v1/auth/github` - initiate GitHub OAuth
- `POST /api/v1/auth/api-keys` - create an API key

## Testing

Use `make backend-encrypted-test` from the repository root for the meaningful
real-service flow. For infrastructure-free unit tests, run
`nix develop -c env GOWORK=off GOFLAGS=-mod=readonly go test -race ./...` here.
