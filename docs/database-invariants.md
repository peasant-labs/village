# Database & Data-Model Invariants

The single reference for village's database intricacies: the migration system's
rules, the governance/licensing data model, the audit triggers, the `app.*`
GUCs, and the invariants tests are allowed to rely on. If code or a migration
changes any of these, this file changes in the same commit.

Companion documents: [`deletion-data-lifecycle-model.md`](deletion-data-lifecycle-model.md)
(deletion semantics + §7 lawful basis), the checklists in `AGENTS.md`
(*Adding a license*, *Adding a visibility tier*), and the header comments of
`backend/internal/database/migrations/026_license_governance.up.sql`.
Cross-system storage security, including envelope, read/write, rotation, and
cutover invariants, is canonical in
[`transcript-storage-security.md`](transcript-storage-security.md).
Provider provisioning and the current combined migration/runtime database-role
boundary are documented in
[`railway-cloudflare-r2-activation.md`](railway-cloudflare-r2-activation.md).

---

## 1. Migration system

- **Numbered pairs, immutable once shipped.** `NNN_name.up.sql` / `NNN_name.down.sql`
  in `internal/database/migrations/`. A migration that has been applied to any
  shared environment is never edited - fixes ship as a NEW migration.
- **Version-keyed application.** `RunMigrations` (`migrate.go`) skips a migration
  iff its integer version exists in `schema_migrations`. It never inspects
  content - which is why a same-numbered rewrite is invisible to it (the burned-025
  lesson below).
- **Body and registry are atomic.** Every migration runs in one bounded pgx
  transaction under the namespaced Village advisory transaction lock. The exact
  version check, SQL body, and one `schema_migrations` insert commit together.
  Migration files contain no transaction control. A failed body or registry
  insert rolls both back; an ambiguous commit is retried rather than repaired by
  hand, and the locked exact-version check safely skips or reapplies it.
- **Registry invariants live in ONE test.** `migrations_registry_test.go` pins
  strictly-increasing versions and `highest == wantLatestMigration` (bump the
  const in the same commit as a new migration). Per-migration test files assert
  only their own migration; prior migrations' tests are never retrofitted.
- **Version gaps are legal** (19 and 25 are absent). **025 is deliberately
  unregistered and must not be reused.** Migration 026 converges databases that
  may already carry a `version=25` registry row; that row is left untouched.
- **026 is a convergent fixpoint.** All DDL is guarded (`IF NOT EXISTS` /
  `DROP … IF EXISTS`; triggers use `DROP TRIGGER IF EXISTS` + `CREATE` since
  `CREATE TRIGGER` has no guard) and **ordered drop-first**: old-generation
  objects are dropped before any final-design object whose NAME they hold -
  index and relation names share one schema-wide namespace, so gen-1's
  `idx_gov_events_transcript` must be freed before the guarded audit-index
  create, or the guard silently skips.
- **Guarded DDL's compensating control** is
  `TestMigration026_ConvergesAllEnvClasses`: fresh / gen-1 / gen-2 scratch
  databases must reach the IDENTICAL schema at catalog granularity
  (columns+defaults, named constraints, indexes, triggers, function bodies).
  Guards silently skip; only this diff proves convergence.
- **A superseding migration's down.sql reverses its FINAL design only** - it
  does not resurrect the superseded generations (documented asymmetry).
- **028 adds owner-scoped association identity.** `transcript_associations` is
  keyed by `(owner_id, association_id)` and has a second unique key on
  `(owner_id, transcript_id, observed_commit_sha)`. The composite transcript FK
  proves an owner cannot bind an association to another owner's transcript; the
  schema-derived opaque-ID shape check and immutable-update trigger make the
  ledger append-only. Exact replay is a
  no-op; rebinding or adding a second ID for the same relationship is rejected
  before the publish mutation. `annotations.target_association_id` references
  that owner-scoped key and may be populated only for an otherwise-empty
  `target_kind='association'` arm.
- **029 makes annotation dedup owner-scoped.** `content_hash` describes a
  producer's canonical annotation payload and does not contain the Village
  account id. `annotations_owner_content_hash_key` is therefore
  `UNIQUE(owner_id, content_hash)`: two owners may persist byte-identical
   annotations, while a replay for one owner updates only that owner's row.
- **030 gives Village-created manual labels an exact transcript locator.**
  `annotations.target_transcript_id` is nullable and references `transcripts(id)`
  with `ON DELETE CASCADE`. New manual session/entry labels always write it,
  even when their annotator merely views a public or shared transcript. Their
  Village-only, versioned hash includes that UUID, so one viewer can label two
  same-`local_id` transcripts independently while a repeat on one exact target
  remains idempotent. Existing human manual rows are backfilled only when their
  historic entry/session local id resolves to exactly one transcript in the full
  catalog, so a viewer-owned label may resolve to a publisher-owned transcript.
  Zero or duplicate local-id candidates remain NULL and retain the old
  owner-scoped local-id lookup. Pushed schema annotations never receive this
  local-only hash or locator.
- **031 activates encrypted transcript descriptors on a clean database.** It
  takes `ACCESS EXCLUSIVE` on `transcripts`, refuses any existing row, and adds
  non-null `wrapped_data_key`, closed `encryption_algorithm`, and positive
  `key_version` state plus the key-version index. Its writer trigger requires
  transaction-local `app.transcript_writer_version=1` for INSERT, DELETE
  (including account cascades), and updates to storage, encryption, hash, or size
  fields. Metadata-only updates remain outside this compatibility fence. The
  marker is compatibility metadata, not authentication or authorization.
- **032 records accepted publication currency.**
  `transcripts.accepted_request_operation_fingerprint` is nullable for publications made
  before the authoritative protocol and otherwise stores one lowercase SHA3-256
  operation fingerprint. Publish writes it atomically with metadata, content
  hash, commits, and association appends, then rereads the complete association
  ledger in canonical order for the response.
- **033 records who drove a session.** `transcripts.session_origin` is
  `TEXT NOT NULL DEFAULT 'unknown'` under the closed menu check
  `transcripts_session_origin_menu` (`'user'`, `'agent'`, `'unknown'`). The menu
  is mirrored in Go by `internal/sessionorigin.All`, and a value read out of the
  column passes `Origin.Validate()` before any caller uses it, so an
  out-of-menu value fails closed instead of being guessed in either direction.
  The value is resolved declared-first. The producer that recorded the session
  held the raw harness record, so when the published payload carries
  `sessionDetail.sessionOrigin` of `'user'` or `'agent'` that declaration is
  what the column stores and this server's classifier is not consulted at all. A
  declared `'unknown'` is a different instruction: the producer looked and could
  not tell, so it returns the question here and the classifier decides. A
  payload with no declaration - typically a producer older than the field -
  falls back the same way, so a declared `'unknown'` and an absent field behave
  identically. The column never stores a declared `'unknown'` verbatim: this
  server holds the content and has a working classifier, so recording the
  publisher's word would be strictly worse than what it decides for the same
  payload itself. A declaration outside the menu is refused with `400` before
  anything is written, because classifying instead would silently hide the
  disagreement with what the publisher said.
  The fallback classification is one shared pure function: a payload with a real
  user turn carrying content, or with any turn that opens with a command wrapper
  whatever its wire role, is `'user'`; a payload with neither of those in which
  assistant or tool work still happened is `'agent'`; anything else is
  `'unknown'`. The command wrapper names come from the shared redaction
  package, not from local literals, because the role a recorder assigns a
  command turn has changed over time and both shapes describe the same person.
  Publish and republish resolve the validated payload and write the column in
  the same audited transaction as the rest of the metadata. A declared value and
  a classified one land in the SAME column, so discovery, the `origin`
  parameter, the row badge, the deep link, and the maintenance backfill read one
  value and need no knowledge of where it came from. Historical rows keep
  the `'unknown'` default until an operator runs the origin backfill, which
  updates them one row at a time as the system actor. `'unknown'` is the
  fail-safe value: only `'agent'` is collapsed out of root-level discovery
  lists, and `'unknown'` is listed exactly like `'user'`. The column scopes
   DISCOVERY only - it is not an access control, and a direct link to an
   `'agent'` transcript still resolves normally.
- **037 makes the pull request prompt-attachment lifecycle representable.**
  `pull_request_attachments` holds one row per observed pull request
  (`UNIQUE (github_repo_id, number)`), one nullable timestamp per state, the
  GitHub object ids the posting path later fills in, and a closed `state` menu
  (`requested | waiting | preview | attached | detached`) under
  `pull_request_attachments_state_menu`. `pull_request_attachment_transcripts`
  binds transcripts to an attachment by `position` and records
  `previous_visibility`, the `transcripts.visibility` value read, under the
  transcript's publish lock, when the binding is made. It is recorded once per
  (attachment, transcript): re-binding preserves the first snapshot. Attaching
  binds only: it never moves a transcript's visibility and never opens a share,
  so for a binding made that way the value is a record, not something detach
  restores. Attaching used to widen, and the bindings it left are the only ones
  detach restores (migration 044). **`state` is
  changed by exactly one Go function**, `internal/promptattach.Transition`, over
  the single statement `UpdatePullRequestAttachmentState`, which is conditional
  on the state the caller read (`state = expected_state`). That is
  expected-state matching, not a revision fence: two moves to the same target can
  both succeed and an A->B->A sequence passes the predicate, so a caller that
  needs serialized history binds its read and write in one transaction. Recording
  a NEW attachment initialises `requested`; any other state is reachable only
  through `Transition`. The transition
  table is closed and exhaustively fixtured
  (`internal/promptattach/testdata/transitions.yaml`); every pair it does not
  name is refused. The same migration adds `users.preview_before_attach`
  (default false), `groups.post_prompts_check` (default true), and
  `groups.prompts_check_mode` (`informational | required`, default
  `informational`, under `groups_prompts_check_mode_menu`), the mode menu
  mirrored in Go by `promptattach.CheckMode` / `AllCheckModes`. The attachment
  tables carry NO governance trigger and need no `app.actor_id`: they are not a
  disclosure axis. Attaching writes no `transcripts` row at all, and releasing a
  binding an older attach widened is the audited `transcripts` write it always
  was, attributed to the owner.
- **038 records accepted webhook deliveries; 040 makes the ledger resumable.**
  `github_webhook_deliveries` holds one row per verified GitHub App delivery:
  `delivery_id` (the opaque `X-GitHub-Delivery` value) is the PRIMARY KEY.
  Migration 040 adds `event_type` and the raw `payload`, which is what a poller
  would need to work the row without another delivery, plus `status`
  (`pending`/`handled`/`failed`), `attempts`, `last_error`, and
  `handled_at`/`failed_at`. The receiver
  authenticates the RAW body by HMAC (`X-Hub-Signature-256`) before writing
  anything, and records the delivery with its payload BEFORE dispatch, so the
  order is verify, then record-with-payload, then handle, then mark handled.
  A redelivery of a `handled` row is acknowledged as a replay and is not
  dispatched again; a redelivery of a `pending` or `failed` row is dispatched
  again, which is the only recovery there is, because GitHub does not redeliver
  failed deliveries automatically and a redelivery carries the same id. Rows
  written under 038's at-most-once model were backfilled to `handled`, since a
  recorded delivery was never retried under that model. `handled` is absorbing:
  a late failure from a concurrent attempt cannot downgrade it.
  This is AT-LEAST-ONCE, not exactly-once. The record, dispatch, and completion
  writes are not one transaction, so a successful dispatch whose completion
  write fails, or two concurrent deliveries of one id, can dispatch the same
  effect more than once. That is safe only because the effects are idempotent,
  so a handler that posts must key on the pull request rather than append. The
  table carries no FK and no trigger: it is
  a dedup and attempt ledger, not a disclosure axis, so it needs no
  `app.actor_id`.

- **041 binds an attachment to the collective that enabled it.**
  `pull_request_attachments.group_id` names the collective whose owner opted in
  by linking the repository. The installation and the repository's privacy are
  NOT stored: they are read through the collective's current
  `collective_repositories` row at call time, so a re-link refreshes them
  instead of freezing a value a reinstall or a visibility change would
  invalidate. The column is NULLABLE with `ON DELETE SET NULL`, and that is the
  point: a collective can be deleted and its repository links cascade with it,
  so a CASCADE here would delete the attachment's bindings, and with them the
  `previous_visibility` a binding an older attach widened still needs, leaving
  that transcript widened with nothing left to restore it from. SET NULL keeps
  the bindings. An attachment whose collective is gone cannot post or detach,
  and the lifecycle fails closed rather than guessing.

- **044 tells the bindings an older attach widened from the rest, and records
  the author's choice to link automatically.**
  `pull_request_attachment_transcripts.attach_widened` is `BOOLEAN NOT NULL`
  with NO default. `previous_visibility` cannot tell the two kinds apart: under
  both rules it is the visibility before the binding, so a binding that raised
  a private transcript to public and a new one whose owner later made the same
  transcript public by hand hold the same row and the same current value, and
  nothing else in the database separates them. The migration adds the column
  with a constant `DEFAULT true`, which marks every binding that exists when it
  runs (each one written by an attach that widened) without rewriting the
  table, then drops the default, so every later insert must state the value.
  The one application writer, `AttachPullRequestTranscript`, states `false` as a
  literal, so no caller can create a binding that detach would narrow, and its
  re-bind preserves the column, so a retry can never turn a widened binding into
  one detach leaves alone. Detach touches a binding only when it is marked: it
  withdraws the linking collective's share, restores the recorded visibility
  when it is narrower than the visibility now (a restore to `private` stays
  `shared` while another collective holds a live submission, so detaching never
  takes away a grant the owner made), and clears the mark
  (`ReleasePullRequestAttachmentTranscript`), all in one owner-attributed
  transaction under the transcript's publish lock, the lock an owner's unshare
  holds. Detach keeps every binding, so a detached pull request still lists the
  transcripts it held; the next attach cycle clears them first, releasing any
  still marked, and binds afresh. The same migration adds
  `users.auto_attach_pull_requests`, the author's choice to link their own
  transcripts when a pull request opens in a repository a collective they
  belong to links. It is separate from `preview_before_attach`, which asks
  before each attach. Migration 046 changes its default to `true` (the product
  default) without rewriting an author's stored choice, so an account created
  after it links automatically while an account that saved `false` keeps it. `GET` and `PATCH
  /users/me/settings` carry both; a PATCH that carries one leaves the other as
  stored, through one UPDATE that reads an omitted field as NULL
  (`UpdateUserAttachSettings`). Because the binding
  column has no default, code older than 044 cannot bind once the migration
  has run: during a rolling deploy its attach fails loudly and a retry after the
  rollout succeeds. Its detach still works and treats every binding as widened,
  so older instances are drained before the migration runs (or detaches held
  during the roll); the same holds after a down migration.

- **047 records how each membership came to exist, and adds invitations and
  the notification address.** `group_members.origin` is `creator`,
  `self_join`, `invitation` or `legacy` (CHECK). The migration adds it with a
  `legacy` default, marks the creator's own owner row `creator` (an owner row
  whose account is `groups.created_by` can only have been written by create),
  and drops the default, so every later insert must state its origin; no
  existing row is guessed into a consented origin. `creator` requires role
  `owner` (`group_members_creator_is_owner`). The one-way trigger
  `trg_group_member_origin_write_once` refuses every change of origin except
  `legacy` to `invitation`. The same migration adds `collective_invitations`,
  `user_notification_emails` and `user_daily_quotas` (see §3). Like 044, the column has no
  default after the migration, so code older than 047 cannot add a member:
  during a rolling deploy its create, join and add fail loudly until the
  rollout finishes.

- **048 records the publish metadata object and village's own content
  rewrites.** `transcripts.publish_metadata_key`, `publish_metadata_hash` and
  `publish_metadata_size` describe a second encrypted object holding the
  validated publish metadata, the way `blob_key`, `content_hash` and
  `blob_size_bytes` describe the content. They are all NULL or all set
  (`transcripts_publish_metadata_complete`); the key has the opaque
  `transcripts/<uuid>.bin` shape and never equals `blob_key`
  (`transcripts_publish_metadata_key_not_blob_key`), so a writer bug cannot let
  the metadata object overwrite the content object; the hash is 64 lowercase hex digits and the
  size is not negative. They are not derivable: the hash and size authenticate
  the decrypted object before anything reads it, so they cannot be recomputed
  without decrypting the object they validate. The client name and version have
  no columns; they live inside the stored object and no query filters on them.
  Setting or replacing the metadata object does not touch `updated_at`: it always
  runs in the same transaction as the content write that does.
  **The writer fence now covers the object too.** `trg_transcript_writer_version`
  is recreated to fire on `UPDATE OF` these three columns as well as the
  six it already watched, so a write to any of the nine needs
  `app.transcript_writer_version=1`. The down migration recreates it with the
  original six. The fence checks only the marker, which older binaries also
  set, so it cannot stop them: an older instance's republish, rewrite or
  delete during a rolling deploy leaves the metadata stale or orphaned, or
  writes no tombstone, until the next republish. Drain older instances before
  048 takes traffic. `transcript_content_rewrites` keeps one row per replacement of
  stored content by village's own rewrite, keyed `(transcript_id,
  installed_content_hash)` and deleted with the transcript. It records only the
  raw fact `replaced_was_legacy` (the replaced content was legacy JSONL), which
  cannot be recovered once the rewrite has replaced it. Re-recording an
  installed hash keeps the first row (`ON CONFLICT DO NOTHING`), so
  `replaced_was_legacy` sticks once true. Lineage is derived,
  never stored: `IsLegacyLineageContent` walks installed to replaced hash and
  answers true when any step was legacy, so a chain that began from legacy JSONL
  stays legacy. The table has no trigger and no `app.actor_id` requirement; it
  is not a disclosure axis. Every full-row transcript column list (the sqlc
  queries and the handler's `transcriptSelectColumns`) ends with the three
  columns, because rows scan into `sqlc.Transcript` by name.
  **A rewrite moves both objects in one transaction.** Migrate-on-read writes
  the canonical body and, when the row has a metadata object, the same
  metadata again under the new generation's fresh data key. The transaction
  that compare-and-swaps the content descriptor also replaces the metadata
  columns, conditioned on the row still holding the metadata key the rewrite
  read (zero rows fails the transaction), and records the rewrite. A
  compare-and-swap that matches no row means another writer moved the row
  first: nothing else runs, the candidate objects are deleted, and nothing is
  recorded. Only Village's own rewrite records a row, so every
  `installed_content_hash` is content Village produced, never bytes a
  publisher supplied. A replaced generation whose identity is pending names no
  hash, so its rewrite records nothing.
  **Publish sets the object in the row's own transaction.** An authoritative
  publish or republish writes the metadata object with the body and sets the
  three columns in the transaction that creates or updates the row; a legacy
  publish sets all three NULL. An exact fingerprint replay writes nothing and
  keeps the stored object, and since the client is outside the fingerprint, a
  republish that changes only the client is such a replay. Every cleanup
  decision that deletes or retains a body generation (candidate, superseded,
  or delete target) applies to its metadata object too, so a republish that
  switches to legacy deletes the old metadata object with the old body.
  A transcript delete also deletes its subagent transcripts: every session of
  the same owner whose `parent_session_id` leads to it, at any depth
  (`ListOwnedSubagentTranscripts`). A session whose parent is not published is
  under nothing, and sessions that name each other in a circle are not each
  other's subagents. The delete takes the publish lock of every one of these
  sessions, re-reads their rows under transaction row locks, and removes them in
  ONE transaction: all of them go or none does. That transaction locks the
  owner's `users` row first (`LockOwnerPublishes`, `FOR UPDATE`). A publish
  transaction takes the same row `FOR KEY SHARE` before anything else, so the two
  wait for each other, and no session can be published or gain its parent between
  the list of subagents and the commit. A new writer of `parent_session_id` must
  take that lock too. A subagent it finds without holding its publish lock rolls
  it back, and it starts over with the wider set. It then
  retains the advisory locks through post-commit object cleanup, which runs
  detached from the request. Account deletion does not take those advisory
  locks, so the row re-reads must also tolerate an account cascade winning.
  Attachment refresh follows a committed delete even when object cleanup
  fails, after the advisory lock is released. A committed delete removes the body and metadata objects that
  `DeleteTranscriptReturningDescriptor` returned, never the handler's earlier
  read, which a rewrite or republish can replace in between; returned columns
  that do not map delete nothing and answer 500 with reconciliation evidence.

- **049 stores transcript integrity results, inherited flags, a content-free
  post-deletion record and the check ledger.** Four tables, none a disclosure
  axis, so none carries a governance trigger or needs `app.actor_id`. Every
  closed set and shape is a named CHECK (hash, version, verdict, status, error
  class). The view `transcript_integrity_open_flags` holds the open-flag rule.
  The down migration drops the view and the four tables. Details: §3, "Transcript
  integrity (migration 049)".
- **050 adds `transcripts.conversation_turn_count` and the generated
  `transcripts.displayed_turn_count`.** No index, trigger, backfill or GUC. See
  section 2, "Conversation turn count (migration 050)".
- **051 prepares content revisions.** It adds a revision and a private
  authenticated-identity slot without reading or changing object storage. The
  default for pre-existing rows and new inserts is one. See section 2,
  "Content revision identity (migration 051)" for the constraints and rollout
  boundary.
- **052 adds the operator content-repair ledger.** Its closed action, phase and
  failure sets, paired identity checks, derived actor, immutable-update trigger
  and direct-delete guard are described in section 2, "Operator content
  repair". Restore attempts require a complete prior identity, and a partial
  citation index covers terminal outcomes. The ledger cascades with its
  transcript; it is neither a disclosure axis nor rewrite lineage, and it adds
  no GUC.
- **053 records content availability and a retracted link's last collective
  audience.** `content_state` is `present` or `unavailable`, defaults to
  `present`, and is not a governance axis. The deletion trigger captures the
  approved shares of a `shared` transcript before its children cascade. The
  retained audience has no transcript FK and no owner or content; it leaves with
  its collective. Both migration down files refuse: see §5 and §6.
  PostgreSQL 16 can add the constant non-null default without a table rewrite,
  but `ALTER TABLE` takes an `ACCESS EXCLUSIVE` lock, and validation of the new
  CHECK scans existing rows while that lock is held until migration commit.
  Schedule this migration as a deploy step with sufficient lock and scan time;
  the runner's transaction timeout applies. Drain older binaries before declaring
  any content unavailable, since they do not check the new state.
- **Republishing a recorded loss refuses before object access.** After an exact
  accepted-fingerprint replay has been recognized, a republish of an
  `unavailable` row returns 409 with operator guidance before reading its object,
  narrowing visibility, or staging a candidate. The replacement transaction
  rechecks the state under its row lock; if it moved after classification, it
  refuses and follows the existing candidate cleanup and audience-restore path.
  Declaring a loss and restoring its ciphertext remain operator-only operations.
- **The pull list does not offer a recorded loss.** The pull list and its count,
  unfiltered and filtered by collective, exclude `unavailable` rows, because
  every pull read of such a row answers 404. A transcript the list offers can
  be fetched; a restored transcript reappears with no other change.
- **057 tracks the annotation identity a transcript serves.**
  `transcripts.annotation_identity_revision` is a `BIGINT NOT NULL DEFAULT 0`
  counter (nonnegative CHECK), served on the pull envelope as
  `annotationIdentityRevision` and never written by application code. Three
  triggers own it, so no application write path can forget a bump:
  `trg_annotations_annotation_identity_revision` advances every transcript an
  annotation targets on INSERT and DELETE, and on UPDATEs that change the
  author (`owner_id`), the targeting (`target_transcript_id`, `session_id`,
  `entry_session_id`, `target_association_id`), or the stored author display
  (`annotator_name`, `annotator_kind` - an agent annotation's served author
  name is the stored `annotator_name`) - the union of the old and new
  targets, once per transcript per row. Explicit non-events: annotation
  value/content edits, `updated_at`-only changes (an idempotent push replay
  whose upsert conflicts and touches nothing else), and transcript
  title/metadata writes. `trg_users_annotation_identity_revision`
  advances every transcript targeted by at least one annotation of a user
  whose served profile changed: `github_username`, `display_name`,
  `avatar_url`, or `is_discoverable` (clearing `is_discoverable` withdraws
  discoverability, so the person is anonymous to viewers with no other
  reveal basis - the person themself and collective owners with a consented
  basis still see the profile; setting it again restores discoverability -
  both are changes of the served identity). Users columns the public-owner
  read does not serve (`provider_username`, the attach settings,
  `updated_at`) are non-events, as are same-value updates (the WHEN clause
  requires an actual change, not merely a listed column).
  `trg_transcript_associations_annotation_identity_revision` advances the
  bound transcript on association INSERT and DELETE, because an association
  change can make an existing annotation start or stop targeting that
  transcript under the association predicate without the annotation row
  changing; that bump is conservative by design. Targeting is the one
  predicate `annotation_target_transcript_ids()` states, mirroring the three
  predicates `CountTranscriptAnnotations` and
  `ListAnnotationsByTranscriptID` count by: the exact transcript UUID, the
  owner-scoped local session/entry id, and the owner-scoped association
  ledger row. The bump is a plain UPDATE of this column only: it names no
  governance axis, writer-fence column, or content-revision column, so it
  fires no other transcripts trigger and cannot recurse, and it rolls back
  with the transaction that caused it. The triggers are row-level: a
  multi-row statement advances an affected transcript once per row, so the
  counter jumps by the row count; the client contract is equality only,
  never arithmetic. The helper returns the targeted transcript ids, so each
  targeting arm is an index lookup (the transcripts primary key, the
  `(owner_id, local_id)` unique key, the association primary key) and a bump
  never scans the transcript table; a profile change costs one lookup per
  annotation of that author. Coverage scope is application writers: association
  UPDATE is impossible (the ledger is immutable since migration 028), so
  only INSERT and DELETE exist to track; no application query mutates a
  transcript's `owner_id` or `local_id`; and the per-viewer reveal clauses
  of `ListPublicOwnersForViewer` (a collective owner sees a member's
  profile through a consented membership or submission) are NOT tracked -
  the counter tracks the global identity (handle, display name, avatar,
  discoverability), so a viewer gaining or losing profile visibility through
  a collective relationship alone (a membership or submission that starts or
  ends, an owner role granted or removed) does not advance it. A client that
  trusts the revision therefore keeps the author view it last read for that
  viewer - including a profile the viewer can no longer resolve - until a
  tracked event advances the counter. That is a documented scope gap; fan-out triggers per viewer relationship are a possible
  follow-up decision and are not implemented. The legacy pull envelope
  does not carry the field. The down migration drops the triggers,
  functions, and column cleanly, but dropping the column while the new
  binary runs breaks its full-row transcript queries: binary rollback
  must precede or accompany the down migration.
- **058 records a contributor's consent to be read by anyone.**
  `transcript_share_attempts.submitted_while_public` is a `BOOLEAN NOT NULL
  DEFAULT false` written only by `trg_share_attempt_public_policy` (see §6)
  and never changed. Every attempt that exists when the migration runs keeps
  the default, so no earlier approval becomes readable by everyone, even in a
  collective that is already `public`. `share_opens_to_every_reader()` states
  the grant (§8). It cannot be derived from existing rows: no row records a
  collective's policy history, and an approval made before the submit surfaces
  showed the notice carries no consent whatever the policy was. Adding a
  constant-default column takes a brief `ACCESS EXCLUSIVE` lock on
  `transcript_share_attempts` without a rewrite. The down migration drops the
  grant function, the trigger and the column; the binary that reads them must
  be rolled back first, and a later up migration starts every attempt at false
  again.
- **061 holds the parts of a publish that has not happened yet.**
  `transcript_uploads` is one unfinished publish and `transcript_upload_parts`
  has one row per encrypted object. Neither is a transcript: no query that serves
  transcripts reads them, and the `transcripts` row is written by the publish
  itself after every part arrived.
  - An upload is open while it has an owner and is younger than 24 hours. A null
    `owner_id` means it is over (published, cancelled, or its account was
    deleted), and its parts are waiting for removal. The `users` foreign key is
    `ON DELETE SET NULL` for that reason: a cascade would drop the only record of
    the object keys.
  - A part's row is written before its object, and is deleted after it. An object
    therefore always has a row, also after a crash. `ON DELETE RESTRICT` keeps
    the upload until its last part row is gone.
  - `stored` is false while the object is on its way and after a newer copy
    replaced it. `idx_transcript_upload_parts_stored` allows one stored copy of a
    part. The sweep leaves a part that is not stored alone for one hour, because
    the request that sends it may still be running.
  - The number of parts, a part's size and the expiry are not stored. The two
    document sizes, `part_bytes` and `created_at` give them.
  - An upload ends in the transaction that stores its transcript. A cancel that
    was answered therefore stops a publish that is still running, and one upload
    publishes once.
  - The transaction that stores a transcript, first or again, locks the
    publisher's `users` row (`LockPublishOwner`, `FOR KEY SHARE`) before the
    transcript row and before it ends the upload. An account deletion locks the
    `users` row first and reaches the transcripts and uploads through their
    foreign keys, so the two always wait for each other in one order. A new
    statement in that transaction must stay after the lock.
  - A part whose write failed keeps its row, because a write whose answer was lost
    can still land. The sweep removes every copy that never counted after one
    hour, also while its upload is open.

  The down migration refuses while a part exists, because it would forget the
  part's object. Only the binary that serves uploads removes parts, so run the
  down before that binary is rolled back: refuse new uploads, let the sweep
  finish, run the down, then roll back. The version leaves a gap after 058 for
  migrations that were in review when it was written.
- **062 states the collective policy once in SQL, as facts and row functions.**
  The fact functions are temporary: village#516 replaces them and rewrites the
  bodies of the row functions. It adds no table, column, index or row. Nine fact functions, each named as
  its Go fact: `principal_owns_collective(role)`, `principal_is_member(role)`,
  `principal_holds_read_grant(role)`,
  `collective_read_setting_is_known(read_setting)`,
  `collective_read_setting_is_contributors(read_setting)`,
  `collective_is_public(read_setting)`, `transcript_is_shared(visibility)`,
  `transcript_is_public(visibility)` and
  `transcript_is_shared_or_public(visibility)`; each is `IMMUTABLE`, never
  NULL. Six row functions (a row function is the SQL function
  `collective_allows_<action>` that states one action's row, its entry in the
  policy table). Three state a row as a truth function of its facts, one for
  each action whose row a statement asks, each a `CASE` with one `WHEN` for
  each alternative of its row:
  `collective_allows_read_transcript_from_facts`,
  `collective_allows_pull_transcript_from_facts` and
  `collective_allows_list_transcript_globally_from_facts`, each with the
  arguments `(read_setting, role, visibility,
  share_has_public_reading_consent)`. Three are for a query:
  `collective_allows_read_transcript`, `collective_allows_pull_transcript` and
  `collective_allows_list_transcript_globally`, each with the arguments
  `(read_setting, role, visibility, transcript, collective)`; each takes the
  consent fact from `share_opens_to_every_reader()` of 058, which it wraps and
  does not change. All are `LANGUAGE sql`, not `STRICT`, with no `SET` clause,
  so PostgreSQL inlines each row function and the fact functions inside it into
  each statement (§8 names the tests that hold that). The down migration drops
  the three functions for a query, the three `_from_facts` functions, then the
  nine facts; 058's function, trigger and column stay. The binary that calls
  them must be rolled back first.

## 2. Licensing data model

### Content revision identity (migration 051)

Segmented reads need a stable content-generation identity that does not change
on metadata edits or encryption-key rotation. A part of a transcript cannot
derive a trustworthy identity for the entire object; the existing nullable
public `content_hash` also cannot represent an authenticated identity while
preserving the legacy pending-hash state. Migration 051 therefore adds:

- `content_revision BIGINT NOT NULL DEFAULT 1`, constrained to be positive;
- nullable `segmented_identity_hash TEXT` and `segmented_identity_size BIGINT`,
  constrained to be both null or both present, with a 64-character lowercase
  hexadecimal hash and a nonnegative size when present;
- an exclusive-slot check: a non-null `content_hash` and a segmented identity
  cannot coexist. At revisions above one, either `content_hash` and
  `blob_size_bytes` together must be valid, or the segmented pair must be valid.

Revision one intentionally tolerates an absent or malformed pre-existing
`content_hash` and an absent or invalid legacy size. The migration does not
authenticate, repair, or invent identity for those rows. The writer is
responsible for authenticating a legacy predecessor before comparing content,
installing an identity only on the matching descriptor, and atomically
recording content replacement and its revision. An uncertain predecessor must
not be treated as proof of absence. A separate later migration will install
the transition guard (migration 054, below); migration 051 itself has no new
trigger and these CHECKs do not enforce transition rules. Until the fleet is
drained and 054 is applied, an older binary can replace a pre-image without
checking or advancing the revision. The compatible writer checks the stored
identity, and an operator reconciles any divergence through the audited repair
path. The guard and its old-binary refusal and counting checks belong after the
fleet-drain gate; they are not provided by migrations 051 or 052. Until the
compatible writer is deployed and old instances have been drained, these fields
must not be used to advertise a segmented generation to readers.

The default is PostgreSQL's constant fast default, so adding the column does
not rewrite the table. CHECK validation still scans existing rows under the
migration lock; plan for that cost. The added fields are internal: sqlc tags
exclude them from JSON, and public projections do not expose them. The migration
is forward-only: its down migration refuses instead of losing evidence that
could cause a revision to be reused. A database restore can rewind revision
state; operators must flush caches and require clients to reload before serving
the restored state.

### Operator content repair (migration 052)

`transcript_content_repairs` records authorized human repairs of stored content.
It is separate from governance events, which describe license and visibility,
and from content-rewrite lineage, which is consumed by integrity checking and
must describe only Village-generated rewrites.

The action set is `clear_malformed_identity`, `restore_attested_generation`,
`replace_third_value`, and `declare_unavailable`. A clear removes a malformed identity without
advancing the revision; a replacement attests the authenticated third value
and advances once. An applied replacement requires a complete prior identity:
an identity-free row has no attested value for a replacement to supersede.
An applied declaration preserves the prior identity pair, including an absent
pair, and keeps the revision. The ledger migration is forward-only: its down
file refuses rather than erasing repair records.
Each row-changing action commits its applied ledger row in the same transaction
as its conditional transcript update. A failed audit insert therefore also rolls
back the change.

A restore changes no transcript column. It requires a preserved ciphertext
copy under a separate opaque key in the same bucket, authenticated against the
stored identity before the existing descriptor is overwritten. An attempted
ledger row commits before the object write, and one terminal row follows.
If a process dies between those rows, a new repair identifies the unresolved
attempt and records reconciliation; it never updates the old row. Without the
ledger, no repair proceeds. Every repair holds the transcript's source-session
publish lock, taken before the row lock, so a publish or owner deletion waits for
it. A repair ID is used once: a restore refuses an ID the ledger already holds
before it attempts or writes anything. Operators must follow
[`transcript-encryption-operations.md`](transcript-encryption-operations.md)
and must not reconstruct the bytes from a hash.

Ledger identities are whole hash-and-size pairs taken from the established
stored slot: the public content identity when present and valid, otherwise the
segmented identity, or NULL/NULL when no identity can be represented. Attempts
and refusals record the prior pair and revision; only applied rows record an
effect. The actor is derived from transaction-local `app.actor_id`, not from a
statement-supplied value. Three triggers derive the actor, refuse updates, and
refuse a direct delete of an existing repair row while permitting the parent
transcript's cascade. An attempt requires a whole prior identity pair, as a
restore cannot start without one. A partial index over terminal citations
supports finding the terminal decision that resolves an earlier attempt. A
no-match delete removes zero rows. The ledger contains no body, object key, key
material or unattested identity; the companion log omits identity and operator
details as well.

### Content revision transition guard (migration 054)

Migration 054 makes the database back the revision arithmetic of the writer.
A pair of `BEFORE UPDATE` row triggers compares every UPDATE of the primary
pair (`content_hash`, `blob_size_bytes`), the segmented pair, `content_revision`
or `blob_key` with the row it replaces. It adds no table and no column, and it
does not read `wrapped_data_key`, `encryption_algorithm` or `key_version`, so a
rewrap keeps its identity and revision. The migration is forward-only (its down
file refuses) and has no INSERT rule: a create takes the default revision 1.

A row is in one of five identity states: `complete` (a canonical primary hash
with a non-negative size), `segmented` (the segmented pair), `hash_only` (a
canonical primary hash without a usable size), `malformed` (a primary hash that
is not canonical) and `free` (no hash). The compared pair is always the row's
stored pre-image identity.

| Pre-image to new | Outcome |
|---|---|
| complete to complete (1a) | an equal pair keeps the revision; a different pair advances it by exactly one |
| segmented to complete (1b) | the same, and the segmented pair is cleared in the same statement |
| complete to segmented (1c) | refused: a usable identity is never cleared |
| segmented to segmented (1d) | the same pair on the same object is a no-op; a different pair, or a move of the object without a complete pair, is refused |
| free to complete or segmented, same object (2a, 2b) | an install: the revision is kept and a writer-supplied change is refused |
| hash-only to complete, same object, same hash (2c) | an install of the missing size: the revision is kept; a different hash is refused |
| malformed to complete, same object (2d) | an install of an authenticated identity over a hash that never was one: the revision is kept |
| free to complete, new object (3, 4) | refused, unless the writer names `content_revision` and keeps it: the approved baseline, which makes no equality claim |
| usable identity to anything unusable (5) | refused; a malformed pair alone may be cleared to free, on the same object with the revision kept (the operator repair) |
| an advance past 2^63-1 (6) | refused |

A statement that changes an identity or the object without changing anything
the table allows is refused with SQLSTATE `TR054`, and the exception names the
operation, the rule and the identity states only: never an id, hash, object key,
path, session id, owner or content. A different identity written to a row that
already had a complete or segmented identity, by a writer that does not name
`content_revision` in its SET list, is counted: the guard advances the revision
by one. This is the older binary's replacement. The same statement against an
identity-free row is refused (rule 3), because the older writer leaves no
identity to compare.

The guard cannot see how a writer learned what it wrote. Whether the old object
was authenticated, or a missing object was classified as definite absence before
a writer asked for rule 4, is the writer's claim; the write fence, the typed
storage outcomes and review are the control. A writer's "naming" of
`content_revision` is observable because PostgreSQL fires
`BEFORE UPDATE OF content_revision` only for a statement that lists the column.
`trg_transcript_writer_version_revision_aware` records that in the
transaction-local `app.transcript_revision_named` setting, and
`trg_transcript_writer_version_revision_guard` reads and clears it before it
decides, so it never outlives the row it was set for. Both trigger names extend
`trg_transcript_writer_version`, so they fire after the writer fence: a
statement without the writer marker still gets the fence's message.

A new identity writer is a change to this table: add its transition here and a
case to `testdata/migration-054-revision-guard.yaml` in the same commit.

### Private organization snapshot issuance

Migration 045 adds `users.github_org_sync_generation`, a nonnegative BIGINT
starting at zero, solely to fence organization fetches. Organization rows cannot
represent a newer EMPTY snapshot once all rows are deleted. Their `fetched_at`
timestamps, the unrelated `users.updated_at`, CLI-only OAuth sessions and
process-local state cannot supply cross-replica issuance identity. This is the
necessary server authority state, not a collective observation cache, shared
wire rule or rename migration. No historical membership is fabricated.

`syncGitHubOrgSnapshot` commits a guarded generation increment under the actor
authority lock BEFORE requesting GitHub. Missing/deleted users and an exhausted
BIGINT refuse without fetching or wrapping. Profile, handle, discoverability and
attachment-setting writers never reset this generation. After external I/O,
installation reacquires the actor lock and locks the user row, compares the
issued generation with the current one, and discards superseded responses. A
newer failed request preserves the prior complete organization set while still
fencing every older in-flight response. A newer empty snapshot therefore cannot
be undone by a delayed earlier login. This works across Handler instances,
replicas and process restarts without wall-clock ordering or locks over GitHub.

Organization pages are fetched from the exact HTTPS GitHub organizations
endpoint, sequentially with at most 100 pages, 100 entries and 1 MiB per page,
and one 30-second external-fetch budget. Redirects and untrusted/repeated page
links, invalid or repeated identities, incomplete pages and failures retain the
prior complete set. Only a fully fetched set matching the current issuance can
upsert rows and delete the exact absent-login set, together in one transaction.
Surviving rows retain their publication visibility. `fetched_at` records an
observation, never decides issuance order. No retry is queued.

The generation MUST NOT enter served user JSON. The column-specific sqlc
override preserves its database tag and emits `json:"-"`, while real mounted
`/auth/me` and public-profile tests assert the exact preexisting public field
membership. Generated SQL/model output is regenerated, not hand-edited. The
down migration removes only this private fence, not organization rows; running
old writers during a rolling deployment cannot provide the new fencing
guarantee, so drain older application instances before relying on it.

### Durable session graph projections

Migration 039 adds `transcripts.input_submission_count` (nullable BIGINT, range
0 through 9007199254740991), `root_session_id` (nullable nonempty TEXT),
`session_purpose` (nullable closed menu: interaction, delegated_work,
helper_review, unknown), and `session_relationships` (non-null JSONB array of
objects, default `[]`). These are query projections of the schema-validated
durable publication, not independently inferred facts. No historical count is
backfilled from `turn_count`: NULL means unmeasured and numeric zero means
measured none. Main transcript turns and saved helper identities remain separate
quantities. Full graph semantics and forbidden read-only fields are enforced by
the canonical schema boundary before publication side effects, not by this SQL
shape backstop.

Absence never erases durable evidence. On the owner re-publish path each graph
column is written only when the uploaded durable detail carries that member; the
update coalesces a SQL NULL to the stored column, and a present measured zero
still writes `0`. A re-publish whose payload carries no graph evidence therefore
preserves the previously stored count, root, purpose, and relationships instead
of resetting them, while a first-time publish with no evidence inserts the
historical absent shape (three NULLs and the default empty relationships array).
The projection is per column, so a payload that carries one member does not clear
the others. The one deliberate exception is `conversation_turn_count`
(migration 050, below), which a republish without the value clears.

Graph targets are owner-local IDs without target foreign keys. Missing parents
do not prevent publication; later publication changes authorized navigation, not
the child's captured encrypted content. The partial owner/root index supports
owner-scoped queries. `(owner_id, local_id)` remains the sole source identity and
idempotency key; equal bodies never merge sessions. Read navigation is never
stored in the encrypted durable envelope. These columns add no governance axis,
trigger writer, GUC, or permission: existing actor attribution, encrypted-writer
fences, append-only audit, and private-before-replacement rules remain in force.

### Conversation turn count (migration 050)

Migration 050 adds two columns to `transcripts`.

`conversation_turn_count` (nullable BIGINT, range 0 through 9007199254740991)
is the publication's `stats.conversationTurnCount`: the number of conversation
turns, the count a reader is shown. `displayed_turn_count` (BIGINT) is
`GENERATED ALWAYS AS (COALESCE(conversation_turn_count, CASE WHEN turn_count < 0
THEN 0 ELSE turn_count::bigint END)) STORED`. It is the one definition of the number a row shows, a total sums and
the "most turns" sort orders by.

- Both columns are query projections of the schema-validated publication, not
  independently inferred facts. The canonical schema boundary refuses a null,
  non-integer, negative or out-of-range value before any publication side
  effect; the CHECK is the SQL shape backstop.
- NULL means unmeasured: the publishing client is older than the field. Numeric
  zero means measured none. The two are never merged.
- Only an authoritative publish stores the value. Its decoder is the one that
  enforces the field. The byte-frozen legacy compatibility contract does not
  define it, so nothing validates a value sent on that path (a JSON null would
  read as absent) and the handler stores none: a legacy publish always writes
  NULL.
- Nothing is backfilled from `turn_count`. A row published before this migration
  keeps a NULL `conversation_turn_count` and shows its stored `turn_count`
  through `displayed_turn_count`. `turn_count` is a different unit (every folded
  turn, system and tool rows included, and other units from older clients), so
  copying it would state a measurement nobody made.
- **A republish that does not carry the value writes NULL.** This is a
  deliberate exception to the migration 039 rule above that absence never
  erases durable evidence. The graph columns describe the session and stay true
  when its content is replaced; this column counts the content that was just
  replaced, so keeping it would show a count of content that is gone. The update
  therefore assigns the parameter directly and does not coalesce it to the
  stored column.
- `displayed_turn_count` is generated and never written. PostgreSQL refuses a
  direct write, so no writer, repair or test fixture can make the displayed
  number disagree with the two columns it is derived from. No read restates the
  fallback: rows serve the column, `GetOwnerTranscriptTotals` and
  `GetGroupTranscriptStats` sum it, and the
  discovery "turns" sort orders by it.
- `displayed_turn_count` is never negative. `turn_count` has no range check, so
  an older publication can hold a negative value; the generated expression
  clamps it to zero. The clamp is a CASE, not `GREATEST(..., 0)`: PostgreSQL's
  GREATEST ignores NULL, so it would show zero for a row that stores neither
  count, where the value is NULL (unknown). A served row must satisfy the contract's minimum of zero,
  and one malformed row must not make a list unservable or a total negative.
  The clamp lives in the column, so the totals sum the column as it is and no
  read repeats it.
- No index backs the sort. The ordering is correct without one; add an index
  only when a measured listing cost calls for it.
- These columns add no governance axis, trigger writer, GUC, or permission. An
  update of `conversation_turn_count` is not a governance event.

- **`licenses`** is the home of license OBLIGATIONS (BCNF: `id` is the key and
  determines every column). The **id set's source of truth is the
  `github.com/peasant-labs/schema` module** (`schema.AllLicenses`); the SQL seed
  repeats it as literals and the integration drift guard pins seed == `AllLicenses`
  exactly. The
  **obligation booleans are village-owned** (peasant deliberately carries only
  the id menu) and every seeded row's full tuple is pinned by test - they drive
  the future collective join-consent screen, so a wrong boolean is a wrong
  legal UX.
- **Obligation model ceiling:** `attribution_required` / `share_alike` /
  `commercial_ok` cover the CC menu ONLY. `proprietary` / `unlicensed` / `*-ND`
  require new axes (e.g. `redistribution_ok`, `derivatives_ok`) -
  an `ALTER`, never a reinterpretation of the existing three.
- **No permissiveness rank / no computed "meet".** Licenses form a PARTIAL order
  on independent axes (CC-BY-NC and CC-BY-SA are incomparable); any scalar total
  order is incoherent. Collective licensing is **decided by the collective at
  creation and consented to at join time** - a human decision, never a computed
  resolution.
- **`transcripts.license_id`** is a nullable `TEXT REFERENCES licenses(id)`.
  `NULL` means *unset/legacy* - nothing was granted; default copyright applies.
  Nothing is ever retroactively licensed; owners license/re-license via the
  audited PATCH path. **A granted license can never be CLEARED** (un-licensing
  is blocked at the PATCH gate with a 400 - CC grants are irrevocable for prior
  recipients; changing to a different menu license stays allowed): through the
  application, `NULL` is reachable only by never having licensed (a sanctioned
  raw-SQL ops correction under a declared actor can still clear, and is audited
  as `license_changed` - mirroring §5's append-only escape framing). Partial index
  `idx_transcripts_license … WHERE license_id IS NOT NULL`.
- **The license menu is enforced on two surfaces**, no longer three: (a) the
  **DB seed** (village-owned; pinned by the migration-026 seed guard + obligation
  tuple pinning against `schema.AllLicenses`), and (b) the **contract module's
  single byte-source** - served via `schema.VillageAPISpecJSON()` and enforced via
  `schema.ValidatePublishRequest`, which read the SAME in-module bytes, so served
  vs enforced cannot drift and follow the `go.mod` pin automatically. The two
  former vendored-bytes guards + the served-spec baseline are RETIRED: the module
  makes that drift class structurally impossible. What still needs a village-side
  guard is the cross-repo 422 error body (`TestValidatePublish_BadLicense_ErrorBodyPinsMenu`)
  and the served-from-module + contract-version pins (`openapi_test.go`).

## 3. Visibility

- The closed set `public | private | shared` is CHECK-constrained in TWO
  immutable migrations (001 `transcripts`, 026 audit table) and mirrored by the
  Go `dbVisibility*` constants (`pull.go`) and the PATCH gate.
- **Widening is a NEW migration that ALTERs BOTH checks** plus the Go constants
  and PATCH switch. A partial widen is not merely incomplete - the audit
  triggers write `NEW.visibility` into the audit table's CHECK, so an
  unrecognized value **blocks the mutation**. See the AGENTS.md checklist.
- `pull_request_attachment_transcripts.previous_visibility` (migration 037) is a
  third stored copy of a visibility value, but it is **not a menu**: it is
  deliberately unconstrained because it copies a value already constrained on
  `transcripts.visibility`, and a third copy of the closed set is the drift this
  split avoids. It records the visibility a transcript held when it was bound.
  Detach restores it only for a binding marked `attach_widened` (one an older
  attach widened, migration 044); for every other binding it is a record and
  never a target. It is never accepted from a caller.

### Showing a person to another viewer

- **One statement decides profile or anonymous.** Every response that shows a
  transcript owner, collective member or contributor, collective creator,
  repository linker, attester, pull request author or requester, or annotation
  author to a viewer resolves that person through `ListPublicOwnersForViewer`
  (`queries/users.sql`), called through `resolvePublicOwners`
  (`handler/public_owner.go`), once per response for every person on it. A
  person is shown as their public profile (id, username, display name, avatar)
  when they are discoverable, when the viewer is that person, or when the viewer
  owns a collective where the person took an act that still stands: a
  membership they consented to (`group_members.origin` is `creator`,
  `self_join` or `invitation`), a pending or approved submission
  (`transcript_shares.status`), or a leftover `pending` join request. The
  origins are a positive list, so an origin added later reveals nothing until
  the statement names it. A `legacy` membership never counts: it predates
  provenance, when an owner could add anyone by username, so it reveals
  nothing about a person's transcripts. The roster is the exception: a collective's owners see every member and join
  request of that collective as a profile (`collectivePeopleFor`), because they
  added or accepted each one and need the id to manage them; other members get
  the rule above. Everyone else receives the anonymous shape,
  which carries no id. No handler restates this rule, and no response to another
  viewer carries the `users` row; `GET /auth/me` returns the caller's own.
- **Identity beside an anonymous person is withheld too.** Organization badges
  (`owner_orgs`, a roster row's `github_orgs`) are empty for an anonymous
  person, an attestation's `org_login` is blank beside an anonymous attester,
  `GET /orgs/{login}` lists only the members the viewer may see as a profile
  (its `member_count` stays the aggregate), a human annotation's
  `annotatorName` becomes `anon` (a handle no account may hold), and the `owner=`
  and `org=` list filters match only owners the viewer may see as a profile, so
  a filter cannot tie anonymous rows to a person or an organization. A
  transcript of an anonymous owner carries none of its repository identity:
  `git_remote`, `git_branch`, `project_hash`, `project_name` and the three
  resolved project fields are null (`withholdRepository`), and the pull
  envelope omits `projectName`. A pull request requester is recorded as a
  GitHub id; it is resolved to the Village account that signed in with that
  identity, and a requester with no account is anonymous like a hidden one.
- **Both pull envelopes withhold the same person.** The pull reads serve the
  envelope a client asks for in the `Peasant-Pull-Contract` header
  (`handler/pull_contract.go`): 0.3.0 carries the `VillagePublicOwner`, and
  0.2.0, the default that released CLIs read without the header, is rendered
  from the 0.3.0 values only through the schema module's `LegacyPull*From`
  converters, so an anonymous person becomes an empty id beside `anon` and
  `projectName` is dropped. Village adds no 0.2.0 blanking rule of its own,
  and the annotation repository fields are withheld before either envelope is
  built. Beside an anonymous owner, the pull annotations read also leaves out
  every annotation whose target is the withheld repository, `project` and
  `file_version` targets (`annotationTargetsWithheldRepository`): such a note
  is about exactly what is withheld, and without its target it would fail the
  schema's `AnnotationSummary` validation in both envelopes. Session, entry,
  annotation and association targets are served as usual.
- **A child session's parent is resolved at read time.** With no owner id on
  the wire, `parent_transcript_id` is how a reader folds a child under its
  parent: the route looks up the transcript published from
  `parent_session_id` within the same owner (`ListTranscriptsByOwnerLocalIDs`,
  one read per page) and keeps it only when the viewer may read it under the
  transcript read policy (`transcriptViewAccess`); otherwise it is null.
- **Which rows are listed.** The roster and contributor queries leave out a
  person who is not discoverable unless the viewer owns the collective or is
  that person: a person always sees their own row. `GET /users/{username}` and
  the project page still answer 404 for a hidden person to anyone but
  themselves, and now return only the public profile shape.
- **The content route and pull annotations withhold the repository too.**
  Neither response carries an owner, so the server decides: for an owner
  anonymous to the viewer, `GET /transcripts/{id}/content` and
  `GET /pull/transcripts/{id}/content` serve the session detail without
  `project`, `workingDirectory`, `gitBranch`, `gitRemote`, any
  `childSessions[].project`, or the harness metadata records `nativeMetadata`
  and `retainedUnknown`, which can carry the working directory and branch
  (`withholdContentRepository`). The pull route first reads stored content
  through the same migrator as the web route, so a legacy blob is served as an
  envelope; content no migrator can read is refused on both routes with 422
  `content_unreadable_for_anonymous_owner`, which retrying cannot change.
  Withheld pull content carries no ETag, because its bytes are no longer the
  stored blob's,
  and annotations leave `targetProjectHash` and `targetFilePath` absent.
  Withheld means null or absent, never an empty string. The `project` and
  `repo` list filters (and the grouped `project_hash`) match only owners the
  viewer may see as a profile, through the same owner set as the person
  filters. Attached pull requests stay visible by design: attaching a
  transcript to a public pull request is the owner's own public act. For the
  same reason the GitHub prompt-digest comment on that pull request names its
  author's handle.
- **The commits list withholds the commit author and message.** A git author
  name or email can name the owner, and so can a message: trailers such as
  `Co-authored-by` and `Signed-off-by` carry names and emails. For an owner
  anonymous to the viewer, `GET /transcripts/{id}/commits` serves each
  commit's `message`, `authorName` and `authorEmail` as null
  (`withholdIdentity`); the SHA, timestamps and order are served as stored. A
  viewer who may see the owner gets every field as stored.
  `GET /pull/transcripts/{id}/publish-metadata`, which carries the same
  commits, refuses an owner anonymous to the viewer outright with its shared
  404.
- **`content_hash` is kept beside an anonymous owner.** The pull envelope and
  transcript rows still carry it: peasant uses it for conditional pulls and
  caching, and confirming a guessed repository from it would need the whole
  blob, which the viewer can only read with the repository fields withheld.
- **Grouped lists keep the owning account off the wire.** Helper grouping needs
  the owner to keep two owners' equal local ids apart, so it travels beside the
  rows (`GroupedScopeResult.ownerKeys`) and the helper-group id is an HMAC under
  a per-process key, so a viewer cannot confirm an anonymous owner by hashing a
  known account id.
- The rule reads `group_members.origin` (migration 047) and otherwise existing
  rows only. It never reads `collective_invitations`: an invitation the person
  has not accepted reveals nothing.

### Membership provenance and invitations (migration 047)

- **No route makes a person a member without their consent.** A collective's
  creator is written by create (`AddGroupCreator`, origin `creator`), a person
  joining an open or verified collective writes their own row
  (`JoinGroupSelf`, origin `self_join`), and an owner invites. The person
  becomes a member only by accepting (`AcceptInvitationMembership`, origin
  `invitation`). The former owner add (`POST /groups/{id}/members`, an upsert
  that also re-roled an existing member) is removed; no statement re-roles a
  member as a side effect of adding one.
- **Accepting is consent, and never changes an existing member's role.** A new
  row is a `member`. An existing row can only be `legacy` (a consented
  member's accept joins nothing new and answers 200); its origin becomes
  `invitation` and its role stays as it was, an owner included. A leftover
  `pending` join request is not a membership yet, so it becomes a `member`.
  An invitation admits the person whatever the acceptance mode, `curated` and
  `verified_only` included (an owner's decision, as the former add was).
- **The creator is never demoted or removed.** `creator` requires role
  `owner` (`group_members_creator_is_owner`), and the role route answers 400
  for the creator before writing, so the CHECK is never the first refusal.
  The remove route answers 400 for the creator's membership too, whether
  another owner or the creator asks; the creator deletes the collective
  instead of leaving it. The guard is in the handler, not the database, so
  deleting the collective or the creator's account still removes the row
  through the cascade. Another owner's role and membership are unaffected by
  this rule.
- **`collective_invitations` holds one row per open invitation.**
  `invited_username` is the handle the owner typed, lowercased, stored for
  every invitation whether or not an account holds it, and it is the only
  invitee field an owner ever receives. `invitee_id` is the account holding
  the handle when the invitation was made or last re-sent, NULL when none
  did, and `ON DELETE SET NULL`, so a deleted invitee leaves an inert row that
  only expires, is revoked, or is re-sent. Re-sending an open invitation
  points it at the account that holds the handle now (a person who signed up
  after being invited, or who took the handle over); a new invitee's row is
  `pending` again, and the owners see no change. `invited_by` is
  `ON DELETE SET NULL` too, with a partial index so the account-deletion
  update finds its rows without a scan, and
  `group_id` cascades. `status` is `pending` or `declined`; accepting and
  revoking delete the row, because the membership's origin is the record and
  no history of a person's answers is kept. `(group_id, invited_username)` is
  unique.
- **Expiry is read-time.** `expires_at` is 30 days of 24 hours after creation.
  Every read and write filters on `expires_at > now()`; an expired row is
  deleted by the next invitation for the same collective and handle. No job
  runs.
- **The invite answer never confirms an account.** The route answers the same
  202 bytes and writes the same row for an unknown handle, a hidden account
  and a discoverable one; only a member who consented answers 409. Inviting a
  handle with an open invitation, pending or declined, is the same 202 with no
  new invitation and no email, so a decline is indistinguishable from no
  answer; the only write is pointing the row at the handle's current holder.
  The handler reads the open invitation, the account holding the handle and
  that account's membership in the same order whether or not an account
  exists, so timing does not tell the two apart.
  Limits: 50 open invitations per collective (counted from the open rows) and
  20 new invitations per inviting owner per day (`user_daily_quotas`, taken on
  the invite's own transaction so a refused invite gives its slot back), both
  429.
- **Daily limits are counted in the database.** `user_daily_quotas` holds one
  row per account, limit (`invitation_sent`, `invitation_email`,
  `verification_email`) and UTC day, `ON DELETE CASCADE` from `users`. One
  conditional upsert (`TakeDailyQuota`) increments the count only while it is
  under the limit and locks the row, so a restart, a second instance or two
  concurrent requests cannot pass a limit. Counts older than yesterday are
  deleted by the next count.

### Contact data (migration 047)

- **`user_notification_emails` is the only place Village keeps an email
  address**, one row per account, `ON DELETE CASCADE` from `users`. It is a
  table of its own rather than a `users` column because several user queries
  return the whole row and the caller's own record is served as JSON; a
  column there could reach responses that must never carry an address.
- The address is returned only in the caller's own settings
  (`VillageUserSettings.notification_email`), never in an invitation, roster,
  profile or log. `verify_token_hash` is the SHA-256 of a one-time
  verification token, valid 24 hours; replacing the address with a
  different one issues a new token and clears verification. Setting the
  verified address again changes nothing and sends no email (the query keeps
  `verified_at` for an unchanged address as well); setting an unverified one
  again issues a new token. Removing the address clears it and its
  verification but keeps `email_invitations`, so an opt-out survives removing
  and re-adding an address. A CHECK refuses verification state without an
  address.
- **Invitation emails** go only to a verified address whose owner keeps
  `email_invitations` on (the default). They are sent after the invite
  commits and its response is written, off the request path, at most 3 per
  recipient per day (`user_daily_quotas`; over it the invitation exists but is
  not mailed), never retried. Verification emails are limited to 5 per account
  per day (429). The one-click unsubscribe link is an HMAC under
  `EMAIL_LINK_SIGNING_KEY` over the account and an expiry; it can only turn
  `email_invitations` off.

### Transcript integrity (migration 049)

- **Results are a per-version history and a cache.** `transcript_integrity_results`
  holds one row per `(transcript_id, content_hash, scry_version)`, kept on
  republish and deleted only with the transcript. Every row is an automatic
  check asked for while the content was in the checked set (public, or any
  `transcript_shares` row). Leaving the checked set removes no result and no
  flag: the check was asked for while the copy was readable by others, and an
  answer that arrives after the transcript left the set is still stored.
- **Flagged is derived.** A result is flagged when `verdict = 'checked'` and
  `cardinality(flagged_turns) > 0`; `unchecked` never carries turns
  (`transcript_integrity_results_unchecked_has_no_turns`). `flagged_turns` are
  zero-based positions in the top-level turns of the content the hash names.
  A flag produced by a check is never stored.
- **A transcript's open flag is one view.** `transcript_integrity_open_flags`
  has one row per open flag: every inherited row, and every flagged result that
  no later version's `checked` result with no turns on the same content voids.
  Inherited flags and flags on replaced content are never void. Versions are
  compared as numeric arrays (`string_to_array(scry_version, '.')::numeric[]`),
  never as text, so `1.10.0` is later than `1.9.0`; the latest result for a
  content uses the same order and considers only `checked` rows, so an
  `unchecked` answer never hides the turns of a flag that is still open. The
  open-flag check and the post-deletion record both read the view, so the rule
  has one definition.
- **Storing an answer re-tests nothing.** A result is inserted as given
  (`ON CONFLICT DO NOTHING`), whatever the transcript's visibility, shares or
  current content are by then; a flagged answer always counts.
- **`transcript_integrity_inherited_flags`** is the only stored flag: a later
  publish of a session whose flagged copy was deleted has no result behind it.
  `flagged_at` is copied from the record it was inherited from. It cascades
  with the transcript.
- **`integrity_flag_tombstones` is the post-deletion record**, keyed on
  `(owner_id, local_id)` because the transcript row, and with it its id, is
  gone when the record is needed; the local id is the publisher's own session
  id, which a republish carries. It holds no content, hash or turns, survives
  deleting the transcript, and goes with the account (`ON DELETE CASCADE` from
  `users`). Its `recorded_at` is when the deletion happened.
  The delete transaction writes it before removing the row, and only when the
  transcript has an open flag; its `flagged_at` is the earliest open flag's
  date, and a second record for the same `(owner_id, local_id)` keeps the
  earlier date. A first publish (never a republish) by the same owner of the
  same local id inserts an inherited row carrying that date in its own
  transaction.
- **`transcript_integrity_attempts`** is the ledger of check attempts, keyed
  like the results. `status` is `pending`, `done`, `skipped` or `failed`.
  `last_error` is a closed set (`timeout`, `unavailable`, `rejected`,
  `invalid_response`, `too_large`, `read_failed`, `legacy_content`), so no raw
  error text, and therefore no content, can be stored; `read_failed` covers a
  failure to read, migrate or decode the content or metadata. The partial
  index `transcript_integrity_attempts_due_idx` serves the scan for due
  pending attempts; every other lookup leads with the primary key.
- Which transcripts need a check is a query over `transcripts`,
  `transcript_shares` and the results, not a stored list.
  `ListIntegrityCandidates` returns the rows in the checked set
  (`visibility = 'public'` or any `transcript_shares` row) with a known
  `content_hash`, no result for that content under the current checker
  version, and no attempt for that key that is `done`, `skipped`, `failed` or
  not yet due. Content with no result under any version comes first, so new
  content is checked before a version sweep. `IsInIntegrityCheckedSet` carries
  the same predicate text (a unit test holds the two equal); the worker runs
  it on the reloaded row immediately before the read and sends nothing for a
  transcript that has left the set.
- **Taking and ending an attempt.** `ClaimIntegrityAttempt` is a conditional
  upsert: it adds one to `attempts` and holds the key until `next_attempt_at`
  (one transcript's whole check runs under that hold), and returns no row
  while another holder's time has not passed or the attempt is finished. A
  check that answers ends `done`; legacy content and content the service
  refuses as too large end `skipped` (no retry); every other failure stays
  `pending` with `next_attempt_at` pushed back by `min(1 minute << attempts,
  6 hours)` until the sixth attempt, which ends `failed`. A failure inside
  village after the attempt was taken counts the same way: a database error
  while preparing the check is `read_failed`, and an answer that could not be
  stored is a failure with no `last_error` class. The cap is also enforced
  where attempts are listed and taken: neither returns an attempt already at
  six, even one whose end could not be recorded. An attempt that sent
  nothing because the transcript left the set or changed content before the
  read is given back by `ReleaseIntegrityAttempt` (a first attempt leaves no
  row, a later one is due again with its earlier count), so coming back into
  the set still checks it. A check the service refuses for its shared secret
  (401 or 403) is a configuration failure, not the content's: the attempt is
  given back the same way and the pass ends, so a wrong secret burns no
  attempts. An answer from an older checker than the version the attempt
  was taken under (during a rollout) is stored as its own result, and its
  flag counts, but the attempt is given back too, so the newer version is
  still owed an answer. An attempt interrupted by a shutdown is never
  ended, and is due again once its hold passes. A new content hash or checker
  version is a new key with fresh attempts. Every hold and backoff is
  computed in SQL from the database's own `now()`, so a skewed application
  clock cannot shorten a hold or a backoff.

## 4. Governance event taxonomy

- **`governance_event_types`** is a reference table (`id` = the event name)
  WITH a Go constant mirror (`internal/database/governance_events.go`) - by
  decision: governance UIs operate on these codes in both languages; they are
  data model, not an implementation detail. The integration drift guard pins
  seed == `AllGovernanceEventTypes`, so adding a type is one `INSERT` + one Go
  constant, in lockstep.
- Five types: `published`, `license_changed`, `visibility_changed`,
  `governance_changed` (BOTH axes moved in one action - recorded as ONE row so
  a reader never sees a half-snapshot), `retracted`.

## 5. The audit table (`transcript_governance_events_audit`)

- **Append-only, trigger-written, deletion-surviving.** One row = one typed
  event carrying the full post-change policy snapshot (`license_id`,
  `visibility`) + the actor + `effective_at`.
- **No application writer exists.** All five event types are written by the
  DB triggers (§6). Handlers never INSERT into this table.
- **Deletion survival:** `transcript_id` and `changed_by` are RETAINED VALUES
  with **no FK** - the audit outlives transcripts and accounts (hard-delete +
  durable audit; NOT soft-delete). `event_type`/`license_id` keep FKs to the
  never-deleted reference tables. Lawful basis for retention: lifecycle doc §7.
- **Ordering is `seq`** (`BIGINT GENERATED ALWAYS AS IDENTITY`), never
  `effective_at`: `now()` is transaction time, so same-txn events share a
  timestamp. "Latest" = `MAX(seq)` per transcript. Same-instant events are
  legal by design (no `UNIQUE(transcript_id, effective_at)`).
- **Tamper resistance:** `trg_governance_audit_immutable` (BEFORE UPDATE OR
  DELETE) raises unless the transaction set the maintenance escape (§7). The
  trigger - not just REVOKE - because **REVOKE cannot bind the table owner**,
  which is exactly how integration tests connect. Production hardening adds
  `REVOKE UPDATE, DELETE … FROM <app_role>` on a non-owner app role.
- Audit-table INSERTs are unrestricted (append-only ≠ insert-blocked); the
  fail-closed actor rule applies to the `transcripts` triggers that produce
  the rows, not to direct historical appends (which only tests perform).
- **Retraction audience (053):** `transcript_retraction_audiences` stores only
  `(transcript_id, group_id)`, with no transcript FK, owner, timestamp or content.
  The group FK cascades. The deletion trigger records exactly the approved
  derived shares when the old visibility was `shared`. A public or private
  transcript records no audience rows. Transcript and account deletion retain the
  existing governance event and hard-delete the transcript; there is no
  soft-delete. Deletions before 053 have no captured audience.

  On a disposable PostgreSQL 16 database with 100,000 unrelated audit rows and
  20,200 current shares across 101 transcripts and 200 collectives,
  `TestMigration053RetractionPlans` ran `EXPLAIN (ANALYZE, BUFFERS)` without
  planner overrides. The latest-event and latest-retracted lookups each used
  `idx_gov_events_transcript` and visited one row (4 shared buffer hits, no
  reads; 0.023 ms and 0.017 ms execution respectively). The audience insert
  used `transcript_shares_pkey`, visited 200 matching rows (4 index buffer hits,
  no reads) and inserted 200 rows in 4.463 ms. These are synthetic local
  observations, not production latency guarantees; no extra index was needed.
  The reproducible test asserts index selection and the bound, and logs the
  full plans and buffer counts.

## 6. Triggers

The audit triggers (migration 026), the share-derivation triggers
(migration 036), and the membership-origin guard (migration 047).

| Trigger | Timing | Writes | Notes |
|---|---|---|---|
| `trg_audit_transcript_publish` | AFTER INSERT ON transcripts | `published` | **No WHEN clause** - every transcript INSERT requires an actor |
| `trg_audit_transcript_governance` | AFTER UPDATE … WHEN (license/visibility `IS DISTINCT FROM`) | `license_changed` / `visibility_changed` / `governance_changed` | The WHEN clause IS the no-op suppression - a title-only or content_hash-only UPDATE never fires it and needs no actor |
| `trg_audit_transcript_retract` | BEFORE DELETE ON transcripts | `retracted` (from `OLD.*`) | Fires per cascaded row too - the only mechanism covering `DeleteAccount`'s `ON DELETE CASCADE` (migration 010), which runs no per-transcript Go |
| `trg_transcript_writer_version_revision_aware` | BEFORE UPDATE OF content_revision ON transcripts | - (sets `app.transcript_revision_named`) | Migration 054. Fires only for a statement that lists `content_revision` in its SET list; records that the writer is revision-aware. Sorts after the writer fence and before the guard |
| `trg_transcript_writer_version_revision_guard` | BEFORE UPDATE OF content_hash, blob_size_bytes, segmented_identity_hash, segmented_identity_size, content_revision, blob_key ON transcripts | - (RAISE `TR054`, or counts a revision) | Migration 054. The transition guard of the "Content revision transition guard" section; clears the signal before it decides |
| `trg_retraction_audience_immutable` | BEFORE UPDATE OR DELETE ON the audience table | - (RAISE) | Refuses direct mutation; permits a group cascade and the transaction-local audit-maintenance escape |
| `trg_governance_audit_immutable` | BEFORE UPDATE OR DELETE ON the audit table | - (RAISE) | §5 tamper resistance |
| `trg_derive_transcript_share` | AFTER INSERT OR UPDATE ON transcript_share_attempts | the derived `transcript_shares` row | Upserts the row with the latest attempt's status for `pending`/`approved`/`rejected`, and DELETES it for `retracted`/`revoked`. **INSERT OR UPDATE, not INSERT**: decisions, withdrawals and removals are all UPDATEs of an existing attempt |
| `trg_transcript_shares_fail_closed` | BEFORE INSERT OR UPDATE OR DELETE ON transcript_shares | - (RAISE) | Application SQL cannot write the derived row at all. Only the derivation may, and it proves that by holding `app.share_state_derivation`. A foreign-key cascade is allowed through, recognised by its parent row already being gone |
| `trg_group_member_origin_write_once` | BEFORE UPDATE ON group_members WHEN (origin `IS DISTINCT FROM`) | - (RAISE) | `group_members.origin` is written once (migration 047). The only permitted change is `legacy` to `invitation`, a legacy member accepting an invitation. A role change does not fire it |
| `trg_share_attempt_immutable` | BEFORE UPDATE ON transcript_share_attempts | - (RAISE) | Decided attempts (`approved`, `rejected`, `retracted`, `revoked`) are history. The one permitted change is the `decided_by` FK's `ON DELETE SET NULL`, which anonymises a deleted moderator's past decisions rather than blocking the deletion |
| `trg_share_attempt_public_policy` | BEFORE INSERT OR UPDATE ON transcript_share_attempts | `submitted_while_public` (INSERT); - (RAISE on UPDATE) | Migration 058. On INSERT, sets `submitted_while_public` from the collective's current `data_access` for a `pending` or `approved` submission and false for a withdrawal or removal, whatever the writer sent. On UPDATE, refuses any change of it: an approval keeps the submission's record |

- Every trigger function here is `SET search_path = pg_catalog, public`.
- Migration 053 replaces `audit_transcript_retract()` without changing the
  existing trigger: the event and `shared` audience capture commit or roll
  back with the deletion. Capture uses the approved current-share projection,
  before its transcript cascade. The audience trigger uses the existing
  `app.audit_maintenance` escape and introduces no new GUC.
- **`session_origin` is not a governance axis.** It is discovery metadata, so a
  `session_origin`-only UPDATE does not satisfy the governance trigger's WHEN
  clause and appends no audit row. This holds however the value was decided: a
  producer's declaration is stored by the same publish INSERT/UPDATE as a
  classified one, inside the audited transaction as the publisher, and the
  maintenance origin backfill still opens its per-row transaction as the system
  actor. So every writer of the column is attributed even though the column
  itself records no event, and taking the producer's word for the value adds no
  new writer and no new audit obligation.
- **The share-attempt model (migration 036).** `transcript_share_attempts` is
  the written table: every submission of a transcript to a collective is its own
  attempt. `id` is the primary key; `event_num` orders the events within one
  (transcript, collective) pair and `UNIQUE (transcript_id, group_id, event_num)`
  keeps that ordering dense and unambiguous; `recorded_at` is when the event was
  recorded, and it is what the derived row's `shared_at` carries.
  `transcript_shares` is a DERIVED current-state row. Application code NEVER
  writes it - a source guard over `queries/*.sql` parses each statement's write
  targets, and the fail-closed trigger refuses the write even if a statement
  slips past review.
- **Resource aliases do not rename stored relationships.** Canonical
  `/collectives` and deprecated `/groups` routes use the same handlers, current
  authorization and transaction protocol throughout the actual compatibility
  window. Request-body enforcement selects the declared mounted family from
  the same module as the served document. Grouped contribution alone has an
  explicit schema-owned transition envelope: canonical uses `group_id` and
  deprecated uses `groupId`, both with identical authorized `transcriptList`.
  The mounted resource family selects and validates the shared envelope; query
  strings never choose another wire shape. Omitted-view flat output, helper
  groups, database table/column names and attempt identities stay unchanged.
- **Owner history emits the shared attempt contract, not a second actor rule.**
  `ListShareEventHistory` builds `schema.VillageShareEvent`, obtains actor
  capacity from `schema.VillageContributionAttemptActor`, normalizes recorded
  and decision instants to UTC without truncation, and calls the event's shared
  validator before returning any rows. Pending actor is an explicit empty
  string and decision time an explicit null; initial automatic approval may
  retain a null decision. Unsupported stored data fails the whole history read
  rather than silently dropping a row or inventing an actor. Moderator UUIDs
  are never serialized; FK anonymization therefore preserves existing wire
  actor evidence. Attempt transitions and their reconciliation relation remain
  owned by Schema and are checked against actual SQL emission fixtures here.
- **A decision only ever moves an OPEN attempt, one statement or many rows.**
  Both review writers - `UpdateShareStatus` (one submission) and
  `BatchUpdateShareStatus` (a whole selection, `transcript_id = ANY(...)`) -
  carry the same `group_id` scope and the same `status = 'pending'` guard, so a
  decided attempt is never re-decided and an id belonging to another collective
  is never touched. The batch writer RETURNS the ids it actually moved; a caller
  reads every requested id missing from that set as already decided rather than
  as an error, which is what lets a stale queue be acted on optimistically
  instead of being refused whole. Neither writer changes transcript visibility
  and neither crosses the governance-audit axis: the decision is attributed on
  the attempt row by `decided_by`, so no `app.actor_id` is required. Widening
  either writer beyond the open attempt would break
  `trg_share_attempt_immutable`, which holds decided attempts as history.
- **`transcript_shares.shared_at` is the `recorded_at` of the CURRENT LATEST
  event** for that (transcript, collective) pair - when the submission behind
  the present state was made. It is NOT the first-ever submission for the pair:
  a rejected-then-resubmitted contribution carries the RESUBMISSION's time,
  which is what keeps a moderation queue ordered by genuine age rather than
  leaving a resubmitted item ahead of older work forever. It is also NOT the
  approval time - that is `decided_at` on the underlying event. Two shipped
  reads order by this column (`ListPendingGroupShares`, `ListUserSharesInGroup`)
  and two select it, so changing its meaning changes what those screens say.
  The definition is also attached to the schema as a `COMMENT ON COLUMN`, so
  `\d+ transcript_shares` answers the question without finding this document.
- **Why the projection is a TABLE and not a view - measured, not assumed.** A
  `DISTINCT ON` view over the ledger is byte-for-byte equivalent to the stored
  projection, needs no query rewrites (the generated sqlc output is identical),
  and would be refused for writes natively by PostgreSQL. It was still rejected,
  on one measurement: the view's cost is proportional to ACCUMULATED HISTORY,
  because `DISTINCT ON` must sort the entire ledger before any predicate applies
  and `status = 'approved'` cannot be pushed below it without changing which row
  is latest. Holding the corpus and the current state CONSTANT and deepening
  only the history 4.4x, the pull-authorization read went from 0.87 ms against
  the table (flat) to 32 ms against the view. The table's cost is invariant to
  history; the view's is not, and this model exists to accumulate history
  forever with no compaction path. At today's data the difference is about
  2 ms - the concern is about where it goes, not where it is.
- **The projection must always be reconstructible from the ledger, and that is
  TESTED.** `rebuild_transcript_shares()` rebuilds the whole of
  `transcript_shares` from `transcript_share_attempts` and returns the row count
  it installed; it takes an EXCLUSIVE lock, so run it in a maintenance window
  rather than under load. `check_transcript_shares_drift()` returns the number
  of rows where the stored projection disagrees with a latest-event fold, and
  the `transcript_share_drift` view names each one and classifies it
  (`missing_from_projection`, `absent_from_ledger`, `status_mismatch`,
  `shared_at_mismatch`). Both are built on ONE shared definition of "latest"
  (`transcript_share_latest_event` -> `transcript_share_expected_state`) so the
  rebuild and the check can never disagree about what they are comparing. The
  integration suite corrupts the projection in each of those four ways, proves
  the check goes RED for each, and proves the rebuild restores exactly what the
  derivation produced. Keeping a derived table was accepted on this guarantee;
  an untested rebuild would make it a claim rather than a property.
- **The consistency check is also a one-shot maintenance mode:**
  `village-server -check-share-state`. It is REPORT-ONLY - it never writes, so
  it is safe against production at any time - and it exits NON-ZERO when the
  projection disagrees with the ledger, because a silent pass is worthless to CI
  and to the operator who ran it to find out. Repair is the separate, deliberate
  `SELECT rebuild_transcript_shares()`. **Deploying it on this platform has two
  known hazards, both previously hit:** a non-zero exit is read as a crash and
  the service is RESTARTED, so this mode must be deployed as a cloned service
  with **restart policy Never and no public networking**, or a real drift report
  will loop forever re-reporting the same drift; and `slog` writes to stderr, so
  the platform tags ordinary INFO lines as errors and a clean run can LOOK like
  a failure in the log viewer - read the exit code, not the log colour. The mode
  needs PostgreSQL authority only: no object storage and no key authority, so a
  job that cannot decrypt anything is a job that cannot leak anything.
- **The source guard and the database guard are NOT redundant with each other,
  and the database guard is the one with complete coverage.** The source guard
  reads `queries/*.sql`, so it sees DECLARED sqlc statements only. At least one
  query against `transcript_shares` is built dynamically in Go and never appears
  in a query file (`internal/handler/transcripts.go`, the `ListTranscripts`
  filter), so it is invisible to that guard. Today that statement only reads, so
  nothing is at risk - but a hand-built WRITE added the same way would be caught
  by the fail-closed trigger and by nothing else. Do not remove the database
  guard on the grounds that the source guard already covers the writers: it does
  not cover all of them. The reverse also holds - the source guard is what turns
  a new writer into a legible build-time failure naming the statement, instead of
  a runtime error from PostgreSQL that never mentions the attempt model.
- **`transcript_shares.status` keeps its shipped three values**
  (`pending | approved | rejected`, migration 005). `retracted` and `revoked`
  are attempt states only; the derivation DELETES the current-state row for
  them, which is exactly what withdrawal and removal did before the attempt
  model, so every shipped read keeps its behaviour.
- **At most one live attempt per (transcript, collective).**
  `uq_share_attempt_open` is a partial unique index over `status = 'pending'`,
  and an accepted attempt is live by construction because a submission is
  refused while one is live. **Every terminal transition must close the live
  attempt.** A submission still awaiting review is closed IN PLACE, because
  nothing was decided and leaving it open would block re-submission forever with
  no cause the user can see. An ACCEPTED contribution is closed by APPENDING a
  further attempt, because its acceptance is history and the immutability
  trigger refuses an in-place edit.
- **No `app.actor_id` for sharing.** Sharing is not a licence or visibility
  change, so it does not cross the governance-audit axis; `decided_by` records
  the moderator directly on the attempt row. A submission that ALSO moves a
  private transcript to `shared` does cross it, and that write carries the actor
  because it runs inside `inTxAs`/`inTxAsOnConn` like every other visibility
  change. So does an owner's unshare that narrows `shared` to `private` once no
  live submission remains: the withdrawal and the narrowing are one
  `inTxAsOnConn` transaction (§8).
- **The ledger now has a SECOND application writer, and it writes the same
  statement.** `POST /groups/{id}/shares` (`handler/group_shares.go`,
  `BatchShareProject`) offers a whole project to one collective. It appends one
  `transcript_share_attempts` row per transcript through the SAME sqlc statement
  the single share uses (`ShareTranscriptWithStatus`) - there is no batch INSERT
  and no second write path - and, for each transcript that was private,
  `applyMetadataPatch` moves it to `shared`. It adds NO trigger, NO GUC, and no
  new table.
- **Each requested share operation is ONE transaction.** A single transcript's
  entire requested collective set, a whole project's selected transcripts and an
  exact selection of transcripts each commit their attempts and
  already-consented private-to-shared visibility together. Validate every
  target; an invalid, pending-member, removed-member or policy-refused target
  is never silently skipped. Any statement error rolls the operation back,
  including earlier attempts and visibility changes. A refusal cannot widen a
  private transcript with no accepted target. An earlier content upload is a
  separate committed operation, not part of this transaction.
- **Final authority is read under shared writer locks.** After transcript publish
  locks, `inCollectiveAuthorityTx` acquires the authenticated actor's
  `village:collective-actor:<uuid>` key and every requested
  `village:collective-authority:<uuid>` key as transaction advisory locks, sorted
  and deduplicated. The actor key serializes organization-snapshot replacement
  with verified-only decisions. Membership and group-policy reads retain row
  `FOR SHARE` locks to transaction end, including against account-delete cascades.
  The single share checks current ownership, accepted membership and the existing
  `shareStatusForGroup` policy; the batch also checks current project identity,
  consent and unchanged preflight acceptance outcome. The batch takes publish
  locks for the ENTIRE selected set, including previously live submissions,
  rereads every selected ownership/project/current-attempt classification, and
  derives both receipt arrays from those final reads. A previously live target
  revoked while the batch waits refuses and rolls back the whole operation;
  it is never silently omitted, falsely reported already shared or automatically
  resubmitted. A changed batch outcome requires explicit retry rather than
  silently changing what was offered.
  Policy updates/deletion, member addition/join/promotion/removal, review/removal
  of contributions and installation linked-org binding use the same authority
  transaction before their own checks.
  Login organization replacement holds the same actor key and installs its
  complete generation-fenced fetched snapshot atomically. Installation binding
  rereads account identity and organization IDs using that transaction's Querier
  under actor and collective locks, and rechecks current account control and
  ownership immediately before writing. A stale preflight identity never binds
  an organization the caller no longer controls. HTTP success is emitted only after
  commit. Member removal and optional share retraction also commit together.
  No authority-lock holder acquires a transcript publish lock; attachment refresh
  is post-commit. Its affected rows are captured before retraction removes the
  grant join, preserving the existing check-withdrawal exit. No external-service I/O is
  performed under these transactions. Other than the private issuance fence
  above, locking adds no stored state or policy engine; the existing shared
  schema and acceptance rule remain authoritative.
- **Authority database work is bounded.** Each authority transaction, including
  connection acquisition, advisory-lock waits and callback queries, receives a
  15-second context budget (shorter caller deadlines win). PostgreSQL local
  lock/statement timeouts are installed before authority locks and use half that
  budget per statement, so a stalled holder is refused before context
  cancellation would discard the session. Callback queries use the bounded
  context; external attachment refresh runs only after commit/release. Existing
  rollback and advisory-unlock cleanup each have their own bounded context and
  evict uncertain physical sessions. A timeout never reports success or queues
  a retry; an uncertain commit still requires rereading current state. This is
  separate from HTTP WriteTimeout, which does not cancel handler contexts.
- **The ledger refuses a new attempt in TWO distinct ways, and they need
  opposite advice.** `uq_share_attempt_open` refuses a second submission while
  one is AWAITING REVIEW - a duplicate, cleared only by deciding or withdrawing
  the live one; it is partial over `status = 'pending'`, so an accepted
  contribution is live by construction rather than by this index.
  `UNIQUE (transcript_id, group_id, event_num)` refuses two events claiming the
  same ordinal, which happens when another writer appended an event a statement
  could not yet see; ASKING AGAIN SUCCEEDS, because the next read sees the
  committed event. Both are `23505` and are told apart only by the CONSTRAINT
  NAME, so both names are constants in `handler/shares_attempts.go` and
  `classifyShareAttemptConflict` maps them to the closed set
  `shareAttemptConflict`. **Every share path - the single transcript, the whole
  project and the exact selection - classifies through that one function**, and
  each answers either kind with a 409 naming the transcript (the selection with
  the code `conflict`); the first two previously agreed only about the
  open-attempt index and both fell through to an unexplained 500 for the
  ordering conflict. A migration that renames either constraint silently
  disables the mapping, so `TestShareAttemptConstraintNamesMatchTheCatalog` pins
  both names against the live catalog.
- **Sharing a whole project takes the SAME advisory locks as sharing one
  transcript.** `withPublishLocksMany` holds one
  `village:association-publish:<owner>:session:<local_id>` key per selected
  transcript, deduplicated and sorted, on one pinned connection - the keys
  `withPublishLocks` already held, built by the same helper - so a batch and a
  concurrent single share contend rather than interleave, and no two callers can
  take two keys in opposite orders. An exact selection takes the same keys, one
  per listed transcript, through the same helper.
- **The ledger has a THIRD application writer, an exact selection, and it
  writes the same statement under the same locks.**
  `POST /collectives/{id}/shares/selection` (and the `/groups` alias;
  `handler/group_share_selection.go`, `BatchShareSelection`) offers exactly the
  listed transcripts to one collective. It never expands a root into its
  helpers. `project_hash` names the project of the selected ROOTS; a helper
  keeps its own project and is not checked against it. The preflight is one
  statement, `ListOwnerSelectionShareStates`, bounded by the listed ids and the
  owner - never by a project or by the size of the owner's library - and it
  classifies roots (a member of a parent loop is a root, as in the three
  reads) and reads liveness from the ledger with the contribution-family
  fragments. The
  locked write then takes, in this order: the publish lock of every listed
  transcript (`withPublishLocksMany`); `inCollectiveAuthorityTx`'s actor and
  collective transaction locks; the final authority check
  (`readShareAuthority`, the same check `finalShareStatus` makes for the other
  writers); a `FOR UPDATE` row lock on every transcript it would write, in
  ascending id order; and a fresh read of every listed transcript through the
  same statement. Only then does it append one attempt per transcript through
  `ShareTranscriptWithStatus` and move each approved private transcript to
  `shared` with `applyMetadataPatch` in the same transaction, so the governance
  trigger records the visibility change against the actor. It adds NO trigger,
  NO GUC, NO index and no table.
- **An exact selection writes every listed transcript it does not report as
  live, or writes nothing.** A transcript whose latest attempt in the
  collective is `pending` or `approved` - at the preflight, or by the time the
  locks are held - is reported under `already_shared`, gains no attempt, and is
  not a refusal; a selection that is entirely live answers 200 with nothing
  shared. Every other reason refuses the WHOLE request, rolls back anything the
  transaction wrote, and lists every offender with a closed code. Per
  transcript, answering 409: `missing` (no transcript of the caller's has that
  id), `moved` (a selected root whose project is no longer `project_hash`,
  with its `current_project_hash`), `private_unapproved` (private at the
  preflight, or under its row lock, and absent from `private_approvals`),
  `stale_selection` (live at the preflight and no longer live under the locks;
  it is never resubmitted automatically) and `conflict` (the ledger refused the
  attempt). About the caller, answering 403 with one detail and no
  `transcript_id`: `membership` (no accepted contributing membership; an
  unknown collective answers the same) and `policy` (the acceptance policy
  refuses the caller, or its outcome changed while the request waited). A
  `conflict` is unreachable through the application's own writers: every
  ledger INSERT checks the transcript foreign key with `FOR KEY SHARE`, which the
  selection's `FOR UPDATE` row lock blocks, so a competing attempt either
  commits before the fresh read (and is reported live) or waits until the
  selection commits. The mapping stays so that a writer outside these rules is
  answered with a typed 409 rather than a 500.
- **The contribute listing reads the LEDGER, never the projection.**
  `GET /groups/{id}/contributable` answers `already_shared` from
  `transcript_share_attempts` (the latest event of the pair being `pending` or
  `approved`). It touches `transcript_shares` nowhere, which is why it needs no
  entry in the write-fence inventory. Its row bound is an injected handler field
  rather than a SQL `LIMIT`: the listing is deliberately whole, because the
  surface builds a project tree over it and a page would let someone contribute
  part of a project believing they contributed all of it.
- **The paged contribute view counts ROOT sessions and reads the same ledger.**
  `GET /collectives/{id}/contributable?view=paged` (and the `/groups` alias)
  returns one keyset page of contribution families, ordered by the ROOT's last
  activity, `COALESCE(session_end, session_start, published_at, 'epoch') DESC,
  id ASC`; a helper never moves its family, and inside a family the helpers keep
  their order by depth, then `COALESCE(session_start, published_at, 'epoch')`,
  then id. The limit counts roots only; helpers ride with their root. A root is a transcript with
  no `parent_session_id`, whose parent is not one of the owner's own
  transcripts, or that is on a parent loop; a family belongs to its root's
  project, while a helper keeps its own `project_hash`. One statement, scoped to
  `owner_id`, reads the page and its families from a single snapshot, descending
  from the page roots set-wise because `project_hash` carries no index, and
  `(owner_id, parent_session_id)` is indexed only by migration 055; each descent
  step looks up the children of the page's working set through that index, one
  reached row at a time, rather than scanning the owner's transcripts at each
  level. Migration 056 indexes `(owner_id, COALESCE(session_end, session_start,
  published_at, 'epoch') DESC, id)`, the root order itself, so an unfiltered page
  and a cursor page read their roots in order from the index and stop at the
  root limit instead of sorting every transcript of the owner. That key and the
  query's sort expression must stay identical character for character: a key
  that differs only in the COALESCE leaves the index usable for the owner range
  but not for the order, and the plan silently returns to a full sort. The
  migration's integration test plans the generated page query and fails when
  the roots are not cut straight off the index. Each member row of the page is
  then read by its primary key. A session
  that is its own parent, and every member of a longer loop of parents, is a
  root and is listed exactly once; the descent never steps onto a loop member.
  Each member's `latest_status` is the latest attempt per `(transcript,
  collective)` in `transcript_share_attempts`; `already_shared` is true only for
  `pending` and `approved`. Every member carries `session_start` and
  `session_end` when known and omits each when unknown. The cursor is opaque,
  carries no authority and is bound to the viewer, collective and filters; it
  holds the last root's (last activity, id) at cursor version 2, and a cursor of
  version 1 (the earlier order by `session_start`) is a 400 that says to start
  from the first page. Its only schema additions are the two indexes above
  (migrations 055 and 056); it adds no table and no column, and touches
  `transcript_shares` nowhere.
- **The project picker, the paged view and the snapshot view share ONE
  contribution-family rule.** For the same viewer, collective, `q` and
  `provider`, the picker's `matching_count` for a project equals the snapshot's
  count for it, the families the paged view lists for that `project_hash` are the
  snapshot's roots, and the picker's `matching_total` is the number of sessions
  across every paged family. The rule: a session's parent is the transcript of
  the same owner whose `local_id` equals its `parent_session_id` (at most one,
  by `UNIQUE (owner_id, local_id)` from migration 001). A session is on a parent
  loop when walking up its parents comes back to it. A root is a session with no
  parent, or whose parent is not published, or that is on a loop. A family is a
  root plus every session descending from it through `parent_session_id` that is
  not on a loop, and belongs to its ROOT's project. Each parent chain either ends
  at a root or runs into a loop, whose member is then the root, so every session
  of the owner is in exactly one family. The loop test walks up from one
  session, never revisiting a session, and runs only for a session that has a
  child, so it ends on any data and stores nothing. In a descent step the walk
  starts from the parent the step joins from (equal to the child's
  `parent_session_id`), so the planner applies it only to the children the step
  reaches rather than to every transcript of the owner. `q` is trimmed and a blank
  `q` is no search. A member matches when its title contains `q`
  (case-insensitive, `%`, `_` and backslash literal), when `q` equals its
  transcript id (case-insensitive), or when `q` equals its local session id
  exactly. The ROOT also matches when its project's DISPLAYED name
  (the project-name resolver, never raw path or remote evidence) contains `q`; a
  helper's own project name never matches. A family is selected when its root or
  any helper matches, and then every member counts and is returned; `matched` on
  a member is that member's own match. `provider` is an exact `model_provider`
  and keeps whole families that contain at least one session of it (the picker's
  provider facet ignores `provider` but applies `q`). Live is one definition: the
  latest ledger event for the session in this collective is `pending` or
  `approved`. The rule is written once in `contribution_family.go` as SQL
  fragment builders. The snapshot builds its streaming statement from them
  directly; the two sqlc statements carry the same fragment text, which a unit
  test compares with the builders, and a cross-read integration test asserts the
  three equalities through the mounted routes, and that a library with loops is
  listed by every read with each session exactly once. Parameters: unknown
  parameters and parameters another view owns are ignored; a known parameter sent twice is a
  400; invalid UTF-8 or NUL in `q` or `provider`, a bad `limit` or `cursor` (an
  empty `cursor=` included), and a missing or malformed `project_hash` on the
  snapshot are 400. All three reads gate identically: the collective id is parsed
  first, then current membership (403 for a non-member and for an unknown
  collective), then the parameters.
- **Grouped collective candidates and member replay share one scoped read.**
  `ListCollectiveGroupedCandidates` applies the fixed collective, pending,
  my-shares, or contributable predicate before grouping and paging. Collective
  browsing and the flat collective list ask `collective_allows_read_transcript` (062) for
  each row, with the viewer's own membership row, plus the viewer's own rows,
  so they list only public and shared transcripts, for every viewer; pending
  review, my-shares and contributable keep private rows. A viewer who reads a
  public collective only because it is public (the page decision's
  `OnlyThroughCollectiveIsPublic()`, package `collectiveaccess`) is listed and
  counted only the transcripts that the `read_transcript` row allows them to
  read, and their own: public transcripts and the shares with the fact
  `share_has_public_reading_consent`. The stats, models, contributors
  and attached pull-request count take that decision as their
  `only_through_collective_is_public` parameter and then count the viewer's
  own transcripts and ask the same row for a reader with no role, so every
  number equals the transcripts that viewer is shown;
  a viewer who cannot read the page still gets the collective's totals. Pending
  review requires the current owner role. My-shares stays owner-scoped even
  after membership ends.
  Grouped contribution requires current membership and the same acceptance-mode
  eligibility check as submission; candidates already live in the attempt ledger
  are excluded. Its project and search filters survive member expansion exactly.
  The scoped join to `transcript_shares` supplies collective/review state only;
  contribution eligibility remains ledger-derived. These are read projections,
  not writes or authorization grants. The omitted-view, whole-corpus contribute
  read and explicitly confirmed whole-project mutation retain their existing
  semantics.
- **Normalization: `owner_overrides`, `transcript_share_attempts` and
  `transcript_shares` are each in BCNF**, audited against the live catalog.
  `owner_overrides` has one candidate key (its primary key) and every non-key
  attribute depends on the whole of it. `transcript_share_attempts` has TWO
  candidate keys, `{id}` and `{transcript_id, group_id, event_num}`, and no
  functional dependency has a non-superkey determinant - in particular
  `(transcript_id, group_id)` determines nothing, which is the point of the
  model. `transcript_shares` has one candidate key and one dependency on it.
  Two things that look like violations and are not: `uq_share_attempt_open` is a
  CONDITIONAL key (unique only `WHERE status = 'pending'`), which functional
  dependency theory cannot express at all; and the nullable `decided_at` /
  `decided_by` are an anti-null argument, not a BCNF one.
  **`transcript_shares` IS redundant** - every row of it is determined by the
  ledger - but that is redundancy ACROSS relations, a deliberate materialized
  derivation. Normal forms constrain dependencies WITHIN one relation and say
  nothing about cross-relation derivability, so the redundancy is not a
  normalization defect and removing it is a performance question, answered
  above, not a normalization one.
- **Fail-closed attribution:** both mutation-side functions read
  `NULLIF(current_setting('app.actor_id', true), '')::uuid` and **RAISE if
  NULL** - there is NO owner fallback (a guessed attribution is fabricated
  evidence in a legal log; a path that forgot the actor plumbing must fail
  loudly). The account-deletion cascade inherits the deleting transaction's
  GUC, so it stays correct.

## 7. `app.*` GUC registry

GUCs are **context-passing, not credentials** - any session can set its own;
their trustworthiness comes from the server code that sets them after
authenticating. Both are custom Postgres parameters read via
`current_setting(name, true)`.

| GUC | Meaning | Scope | Set by |
|---|---|---|---|
| `app.actor_id` | WHO performs this transaction's transcript mutations. REQUIRED by the fail-closed audit triggers for INSERT / governance-axis UPDATE / DELETE on `transcripts`. | Txn (`set_config(..., true)` / `SET LOCAL`) - except seeds (below) | `Handler.inTxAs` (authenticated user; rejects non-Valid UUIDs) / `Handler.inTxAsSystem` (the ONLY route to the system actor); `scripts/seed.sql` sets it SESSION-scoped (`set_config(..., false)`) because `make seed` pipes autocommit psql where `SET LOCAL` is a no-op; sanctioned ops via `SET LOCAL` in a transaction |
| `app.audit_maintenance` | Deliberate, statement-log-visible escape permitting UPDATE/DELETE on the append-only audit table within one transaction. | Txn only | Test teardown (`purgeAuditRows`, the sole sanctioned cleaner); operator runbooks, with a recorded reason |
| `app.share_state_derivation` | Permission for the ONE sanctioned writer of the derived `transcript_shares` row. Set to `on` by `derive_transcript_share` immediately before it writes and back to `off` immediately after, so the permission never outlives the derivation it was opened for. It is not authorization: it marks the derivation, and everything else is refused. | Txn only (`set_config(..., true)`) | `derive_transcript_share` only. NOTHING in Go sets it |
| `app.transcript_writer_version` | Compatibility marker proving a transcript storage mutation uses the encryption-aware descriptor shape. Exact current value: `1`. It is not authorization. | Txn only (`set_config(..., true)` / `SET LOCAL`) | Every encryption-aware create, republish, rewrite, hash backfill, rewrap, direct delete, and account-delete transaction |

- **The transcript integrity tables (migration 049) add no GUC and no
  trigger.** The registry above is unchanged.
- **Migration 054 adds one internal GUC, `app.transcript_revision_named`.**
  The signal trigger sets it to `on` and the guard trigger clears it in the
  same row's processing; nothing in Go sets or reads it. It is not authorization:
  it only records that a statement listed `content_revision`.
- **Operator content repair (migration 052) adds no GUC.** Its attributed
  transactions set `app.actor_id`; transcript updates also set
  `app.transcript_writer_version`. They do not use `app.audit_maintenance`.
- **System actor:** `00000000-0000-0000-0000-000000000000`
  (`database.SystemActorID`) - the reserved attribution for non-user mutations
  (seeds, backfills, runbooks). It references no `users` row on purpose and is
  unforgeable from the user path: `inTxAs` rejects non-Valid actor UUIDs (a
  zero value would otherwise render as the system id), and `inTxAsSystem` is
  the only code path that sets it.
- **Reserved system-identity range:** the entire
  `00000000-0000-0000-0000-*` prefix (first 80 bits zero - `SystemActorID` plus
  any future named system sentinel; `database.ReservedSystemUUIDPrefix` /
  `IsReservedSystemID`) is fenced out of `users.id` by a CHECK
  (`users_id_not_system_reserved`, migration 027), so no insert path - the
  `gen_random_uuid()` default, raw-SQL seeds, or a future explicit/external-id
  import - can mint a user that collides with the system-actor attribution.
- **Transaction plumbing:** `internal/handler/tx.go` is the ONE transaction
  scaffold (`inTxRaw` private / `inTxAs` / `inTxAsSystem`). Every handler
  mutation of `transcripts` goes through it; under the fail-closed triggers a
  bypass cannot commit a governance mutation at all.

## 8. Related standing invariants

- **`users → transcripts` is `ON DELETE CASCADE`** (migration 010); groups
  cascade from their creator. Account deletion is a DB-level cascade - any
  future per-transcript bookkeeping must therefore live in triggers, not Go.
  Unfinished uploads are the exception: they lose their owner and stay until the
  sweep has deleted their encrypted parts (migration 061).
- **A session lives only as long as its `users` row.** A session cookie or
  bearer JWT is accepted only after `authenticate`
  (`internal/handler/auth_middleware.go`) reads the account it names by primary
  key, so deleting the row ends every session for that account at once; there
  is no revocation list or token version. A missing row makes auth-required
  routes answer `401` and optional-auth routes serve the caller anonymously. A
  failed lookup never grants access: auth-required routes answer `503` with
  `Retry-After`, optional-auth routes serve the caller anonymously. API keys
  were already looked up in the database and go with the account
  (`ON DELETE CASCADE`).
- **`project_hash` is a REQUIRED identity column on transcripts** (migration
  035). It is what makes two transcripts the same project; a name can change and
  can be withheld for privacy, the identity cannot. Production held zero null
  rows when the constraint landed, so there was no backfill, and
  `ALTER ... SET NOT NULL` fails loudly by construction if that ever stops being
  true rather than inventing an identity. The constraint is a BACKSTOP: what
  keeps the column populated is the publish-boundary guard that refuses a
  payload carrying no project hash, with an actionable message. Do not treat the
  constraint alone as the enforcement - a payload rejected only by a NOT NULL
  violation reaches the publisher as a database error rather than as something
  they can act on.
- **`owner_overrides` reserves wider menus than the application implements, and
  the narrowing lives in Go** (migration 034). The table's `target_kind` and
  `field` CHECKs hold the full reserved menus so that implementing a further
  correctable field later is a code change rather than a migration; the only
  pair any route writes today is `('project', 'display_name')`, and that
  narrowing is a typed Go enum at the handler, NOT a second database CHECK. Do
  not add one: two closed sets that must agree forever is exactly the drift this
  split avoids. `target_key` is untyped `TEXT` for the same reason - a project is
  keyed by its 64-hex hash, a transcript would be keyed by a UUID - so the
  handler validates the key's SHAPE for the kind it is writing before the row is
  stored. A malformed key would otherwise be accepted and then match no read
  ever again.
- **`owner_overrides` carries NO governance audit trigger and needs no
  `app.actor_id`** (migration 034). The governance audit fires only on
  `transcripts.license_id` and `transcripts.visibility`, which are the
  disclosure axes; a display name an owner chooses for their own project is
  neither, and the shipped project rename path is already actor-less for the
  same reason. **The condition that reverses this decision:** the table's
  reserved `field` menu includes `redaction_decision`. A redaction decision IS a
  disclosure axis, so if that field is ever implemented the audit decision is
  re-opened BEFORE the migration that implements it lands - not afterwards.
- **`UNIQUE(owner_id, local_id)`** on transcripts (001) - `local_id` is the
  peasant session id; publish upserts by this key (ID-only existence probe +
  locked narrow pre-image inside the publish transaction).
- **Re-publish keeps the audience it found**, and an absent CLI license
  preserves the stored one. Both are pinned from the FOR-UPDATE pre-image
  (`pinRepublishGovernance`) inside the receipt's own transaction: the
  visibility a successful re-publish commits is the one its narrowing read
  under the row lock (next bullet), never a value the request chose. A
  re-publish that carries a license moves that axis in the same update, so a
  restore plus a license change is ONE `governance_changed` row. The restore
  applies only while the row is still the `private` the narrowing left
  (`republishRestoreTarget`). Every writer of visibility holds the same
  advisory lock as the re-publish, so that condition is defensive: under the
  lock nothing else can have moved the row, and if a later decision were ever
  found there it would stand.
- **Re-publish keeps the title and description the owner wrote online**
  (`pinRepublishOwnerText`, on the FOR-UPDATE pre-image inside the replacement
  transaction). The description is always kept, because a publish request
  carries none. The title is kept when it differs from the title the stored row's
  own session values make: `title_generated`, or project and model when that is
  empty (`storedSessionTitle`). A publish writes `title` together with those
  values and an owner PATCH writes only `title`, so a difference means the owner
  changed or emptied it, and a match means the title follows the session. Keep
  it that way: a writer that changes `title_generated`, `project_name`,
  `git_remote`, `model_provider` or `model_name` on its own makes an untouched
  title look like the owner's. A row without `title_generated` whose title came
  from an older rule, migration 007 included, can differ too, and its title is
  kept. Tags are not part of a publish request, so a re-publish leaves them.
- **The title backfill leaves a title its owner emptied empty**
  (`OwnerEmptiedTitle`, read by `server -backfill-titles`). It is the same rule:
  an empty `title` beside stored session values that make one is the owner's
  choice. `title_generated` is still cleaned there. A row whose stored values
  make no title never had one, and the backfill gives it one.
- **Content replacement is private-before-write, and the private window closes
  by outcome.** Publish, owner PATCH, sharing (single and whole-project), and
  the owner's unshare serialize on the owner/local-session advisory-lock key.
  Before a re-publish stages new S3 bytes, any public or shared row is moved to
  private in an actor-attributed transaction (`narrowForRepublish`), which
  keeps the value it read. The narrowing does not guard the new bytes: nothing
  can read them before the receipt swaps `blob_key`, whatever the visibility.
  What the re-publish owes is that the audience comes back:
  - **success** restores that value in the same transaction as the receipt;
  - a **definite failure** (the object write failed, so nothing was staged, or
    the replacement transaction is known to have rolled back) restores it in a
    separate actor-attributed compensating transaction
    (`restoreRepublishAudience`) on the connection that still holds the lock;
  - an **ambiguous commit** restores nothing. The restore committed if the
    replacement did, and nobody can tell which, so the row stays as private as
    it may be: the fail-safe direction. The 500 says the transcript may not
    have been returned to its visibility and names the one action that restores
    it: share it again to the same collectives for `shared`, an owner PATCH for
    `public`. A compensating restore that itself fails leaves the same state,
    says the same, and logs `republish_audience_restore_failed`.

  The narrowing, a replacement that carries a restore, and the compensating
  restore each run detached from the request's cancellation, on a deadline of
  their own (`republishDetachedTimeout`) that starts when that transaction
  starts. A client that hangs up mid-statement would otherwise make the driver
  close the connection that holds the lock, roll the replacement back, and
  leave no connection to restore on. So a republish that narrowed keeps the
  audience past a hang-up: once its object write has completed, the
  replacement commits with its restore; a hang-up before that fails the write,
  which stays on the request, and the compensating restore runs. A republish
  that narrowed nothing, like a first publish, stays on the request. Every
  narrowing refreshes the pull request attachments that bind the transcript on
  the way out, whatever the outcome, because a refresh that ran inside the
  private window has already withdrawn it from the pull request's listing. A
  whole-project contribution decides its flip to `shared`, and the consent that
  flip needs, from the value under the row lock rather than from its earlier
  read: it cannot turn a restored public transcript into a shared-only one, and
  it cannot share a transcript made private while it waited without
  `visibility_confirmed`.
- **A collective's `data_access` decides which of its contributors read.** An
  approved share opens a `shared` transcript to the collective's owners always
  (they own it) and to every person who holds the read grant (the fact
  `principal_holds_read_grant`; today the stored role `member`: a person that an
  owner invited, or to whom an owner gave the role), whatever the read setting.
  A contributor (the stored role `contributor`: a person who joined by their own
  act) holds no grant and reads by the read setting: while `data_access` is
  `contributors` (the fact `collective_read_setting_is_contributors`) every
  approved share; in a `members_only` collective, the default, nothing through
  the collective, and the refusal is `not_authorized`. In a `public` collective a
  contributor reads what every reader may, plus their own; what was approved
  before the collective went public stays with its owners and members. Under a
  stored read setting outside the three values an owner and a holder of the
  grant read, and a contributor is refused with `unknown_setting`. Each member,
  contributors included, reads the collective's repositories. Switching to
  `contributors` does open earlier approvals to the contributors: that is the
  collective owner's choice, for people in the collective only. It is read at
  the time of the request, so changing `data_access` or a role takes effect on
  the next one. Someone in several collectives that hold the transcript reads
  it when any one of them lets them.
- **Collective membership allows a transcript read only after acceptance.**
  A direct shared-transcript read first asks the `read_transcript` row with
  the share facts of `ListTranscriptShareReadFacts` and no membership, then
  with the viewer's roles; the owner and member alternatives need an accepted
  role: `owner`; `member`, which holds the read grant under every read setting;
  or `contributor` where the read setting is `contributors`. A stored read
  value outside the set admits an owner and a `member`. Pending join
  requests and pending or rejected submissions hold no member fact. The
  `pull_transcript`, `read_repositories`, `list_transcript_globally` and
  `see_retracted_notice` rows have the owner and member alternatives alone.
  A pending join request also does not list a collective's repositories
  or their commits, and cannot submit (`acceptedRole`).
  The transcript owner keeps access, and collective owners keep the separate
  review preview of submissions they must decide. That preview lasts only
  while the submission is `pending` and the transcript is not `private`: the
  decision ends it, and so does the author making the transcript private. After
  an approval a collective's owner reads through the approved share, like every
  other member, so only while the transcript is `shared`. That preview arm is
  not part of any function of migration 062: the one-transcript read asks
  `ListGroupOwnersForTranscript` after the `read_transcript` row refuses, and the page of ids
  (`ListReadableTranscriptIDs`), the global lists
  (`ListOwnersMatchingRepositoryFilter` among them) and the paged-read census
  carry it as their own arm, for a `shared` transcript whose submission waits.
  `TestCollectiveOwnerReadWindow` walks a submission through its states and
  holds the first three equal.
- **A list shows a row only to someone its transcript page opens for.** The flat
  and grouped transcript lists and the project page show a `shared` transcript
  to its owner, to whoever the `list_transcript_globally` row of a collective
  that approved it allows, and, while it waits, to the owners of the collective
  that must decide it. A request to join that was not accepted, and a rejected
  submission, show nothing. Totals and filters read the same condition, so a
  count never includes a row that is not shown. One case is narrower than the
  page: a transcript open to everyone through a public collective is listed to
  that collective's members here, and to everyone else on the collective's own
  page. `TestTranscriptListsFollowTheReadRule` compares every list, pull and the
  collective's own page with the transcript page, for every role,
  `data_access`, share status and visibility.
- **Pull asks for the same membership.** `canPullTranscript` and the pull lists
  open a transcript to whoever the `pull_transcript` row of a collective that
  approved it allows (`collective_allows_pull_transcript`).
- **A collective's transcript count leaves private transcripts out.** Every read
  that says how many transcripts a collective holds counts approved shares of
  transcripts that are not `private`, as its own page does. The project page's
  collectives and the repository picker's publisher count follow the same rule.
- **The tag lists name and count tags of public transcripts only.** `ListTags`
  and `ListPopularTags` answer anyone, signed in or not.
- **A private transcript waits for nobody's decision.** Its submission stays
  `pending`, because the author withdrew nothing, but the waiting list
  (`ListPendingGroupShares` and its grouped view), the author's count of waiting
  transcripts (`ListOwnerCollectiveContributions`) and both decisions
  (`UpdateShareStatus`, `BatchUpdateShareStatus`) leave it out: a collective's
  owner must not decide what they may not read. A single decision answers 403
  with the reason, and a batch reports the id in `already_decided`. The
  submission returns to the list when the author shares the transcript again.
  Stored publish metadata follows the same rule
  (`ListSubmittedCollectiveOwnersForTranscript`).
- **A failed read of a fact never allows.** Each read that the policy needs
  answers a fault without allowing: a fault on the viewer's membership read of
  the collective page answers as no membership record (200, `can_read` false,
  the totals of the collective served, no transcript listed, and the fault
  logged); a fault while the pull asks its row answers the 404 of a missing id
  and is logged; a fault on the membership record or the collective record of
  a repository read answers 500 (a missing record answers 403); a fault in the prompt check is returned to its
  caller, which stops the attach or, for a repost, treats the audience as
  moved. For one transcript, a fault on the share facts, or on the viewer's
  roles when the `read_transcript` row did not already allow it with no
  membership, answers 500 on the metadata read (`GET /transcripts/{id}`) and on its collectives route, so a
  fault is not shown as "not found" there
  (`TestAssociationReadErrorsAreNotEmptySnapshots`). The other one-transcript
  routes (content, segments, window, header, and the rest) read through
  `canViewTranscript`, which answers that fault with the 404 of a missing id;
  they fail closed. When the `read_transcript` row allows the transcript with
  no membership the roles are not read, so a fault there does not change the answer
  (`TestTranscriptReadThroughAConsentedShareNeedsNoMembershipRead`).
- **A public collective allows a transcript only with its contributor's
  consent (migration 058).** The `read_transcript` row allows a reader with no
  role, signed in or not, to read an approved share of a `shared` transcript
  only when its contributor submitted it while the collective's `data_access`
  was already `public`, and only while it still is.
  The submit surfaces tell a contributor that anyone can read what they share to
  a public collective, so the submission is the consent; an owner's approval of
  a submission made earlier does not consent for the contributor. A collective
  that switches to `public` allows nothing submitted before the switch, and an
  approval that existed when migration 058 ran stays closed to non-members,
  including in collectives that were already `public` then. Switching back to
  `members_only` or `contributors` withdraws it; switching to `public` again
  allows only consented submissions again. Pending, rejected and withdrawn shares
  allow nothing. `share_opens_to_every_reader(transcript, collective)` of 058
  (its name is shipped) is the one statement of the fact
  `share_has_public_reading_consent` (the contributor submitted the share
  while the collective was public, and it is still approved and public): the
  pair's latest attempt is `approved` with
  `submitted_while_public`, and the collective is `public` now. Five places name
  that function: the three row functions for a query of migration 062
  (`collective_allows_read_transcript`, which every list, count, the batched
  `ListReadableTranscriptIDs` and the paged-read census call;
  `collective_allows_pull_transcript`; and
  `collective_allows_list_transcript_globally`); `ListTranscriptShareReadFacts`,
  whose facts the one-transcript read and the prompt check's
  `readableBeyondItsAuthor` ask the `read_transcript` row with in Go; and
  `ListApprovedShareReadFactsForViewer`, whose facts the one-transcript pull
  asks the `pull_transcript` row with in Go. The consent is the alternative
  `collective_is_public + transcript_is_shared +
  share_has_public_reading_consent` of the `read_transcript` row (the policy
  table below), and this document does not restate it cell by cell: the
  matrix `backend/internal/collectiveaccess/testdata/collective-read-matrix.yaml`
  holds the Go policy and the SQL row functions equal. The key `action` (and
  `facts_for` for the facts statement) of
  `backend/internal/database/queries/testdata/transcript-shares-statements.yaml`
  and `policy_statements` of `backend/internal/handler/testdata/typed-access-files.yaml`
  name every statement that asks the policy; their checks hold that closed set,
  and `TestPolicyStatementsInlineTheirRows` and
  `TestGoBuiltPolicyStatementsInlineTheirRows` hold that each plan inlines the
  row. A retracted transcript's submissions leave with it: every reader that
  the `see_retracted_notice` row of an audience collective does not allow
  gets the 404 of a missing id, signed in or not, also when that collective
  is public, and a reader it allows gets the retracted notice (410).
  `pull_transcript` has no alternative with `collective_is_public`.
- **What one collective allows: actions, facts and one policy table.** Package
  `collectiveaccess`, the collective access policy, says which actions a
  principal may do through one collective. An
  ACTION names an operation (`view_collective_page`, `read_transcript`,
  `pull_transcript`, `list_transcript_globally`, `read_repositories`,
  `see_retracted_notice`); a FACT is a named predicate over one attribute,
  prefixed by the attribute's owner (`principal_`, `collective_`, `transcript_`,
  `share_`); one table gives, for each action, its alternatives (each a
  conjunction of facts, joined with `+`) and its refusal entries in order.
  `principal_agreed_to_collective_terms` is a stub fact: it is never held and no
  row names it; it is for the gated pull, which is not designed. Only members
  pull today, and that is the `pull_transcript` row, not a property of the
  operation. `share_has_public_reading_consent` is the answer of 058's
  `share_opens_to_every_reader`, which already includes "the collective is
  public now"; the alternative that reads it lists `collective_is_public` too.
  The table, one line for each row (`TestPolicyTableIsDocumented` holds this
  block equal to the package's table and to its doc comment):

  ```text
  BEGIN POLICY TABLE
  view_collective_page allows: principal_owns_collective | principal_holds_read_grant | principal_is_member + collective_read_setting_is_contributors | collective_is_public; refuses: lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  read_transcript allows: principal_owns_collective + transcript_is_shared_or_public | principal_holds_read_grant + transcript_is_shared_or_public | principal_is_member + collective_read_setting_is_contributors + transcript_is_shared_or_public | collective_is_public + transcript_is_public | collective_is_public + transcript_is_shared + share_has_public_reading_consent; refuses: lacks transcript_is_shared_or_public: not_shared; holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  pull_transcript allows: principal_owns_collective + transcript_is_shared | principal_holds_read_grant + transcript_is_shared | principal_is_member + collective_read_setting_is_contributors + transcript_is_shared | principal_is_member + collective_is_public + transcript_is_shared + share_has_public_reading_consent; refuses: lacks transcript_is_shared: not_shared; holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  list_transcript_globally allows: principal_owns_collective + transcript_is_shared | principal_holds_read_grant + transcript_is_shared | principal_is_member + collective_read_setting_is_contributors + transcript_is_shared | principal_is_member + collective_is_public + transcript_is_shared + share_has_public_reading_consent; refuses: lacks transcript_is_shared: not_shared; holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  read_repositories allows: principal_owns_collective | principal_is_member; refuses: lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  see_retracted_notice allows: principal_owns_collective | principal_holds_read_grant | principal_is_member + collective_read_setting_is_contributors; refuses: holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  read_sharing_log allows: principal_owns_collective; refuses: holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
  END POLICY TABLE
  ```

  SQL has a row function only for an action whose row a statement asks
  (`read_transcript`, `pull_transcript`, `list_transcript_globally`); a
  statement calls its action's row function and no fact function. The rows of
  the page, the repositories, the notice and the sharing log (`read_sharing_log`,
  no caller yet) are asked in Go only.

  **Scope.** The table says which actions one collective allows on a
  transcript through one approved share. A transcript is also readable in three other ways;
  they are outside the table:

  | way outside the table | where it is written | test that holds it |
  |---|---|---|
  | A public transcript is readable by each reader | Go: `transcriptViewAccess` (`handler/transcripts.go`). SQL: the arm `t.visibility = 'public'` of the three global lists, the Go-built list and `ListReadableTranscriptIDs` | the router proof, each world |
  | An author reads, lists and pulls their own transcript | Go: `transcriptViewAccess`, `canPullTranscript`. SQL: `t.owner_id = <viewer>` in the same five statements and in three pull statements | the router proof, viewer `transcript-owner` |
  | An owner of a collective previews a submission to it while it waits for the decision and the transcript is not private; the decision ends it | Go: `ListGroupOwnersForTranscript` (also read by `attachment_effects.go` and `paged_read_run.go`), after the `read_transcript` row refuses. SQL: `gm.role = 'owner'` in `transcripts.sql`, `grouped_transcripts.sql` and the Go-built list (in a list: for a `shared` transcript only) | router world `owner-preview-pairing`; router check D2 |

  Also outside the table: the test `ts.status = 'approved'` at each call site;
  collective discovery (`SearchCollectives`, `ListVisibleGroups`,
  `ListCollectivesByGitHubOrg`); `ListSubmittedCollectiveOwnersForTranscript`,
  `ListProjectCollectiveRollup` and `ListTranscriptCollectivesForViewer`; the
  `viewer_is_member` of the pull-request statements; the pending-review route.
  A statement's own filter on a fact of the table can only narrow: the row
  function holds the policy. The global lists keep `t.visibility = 'shared'`
  before the `EXISTS` that asks their row, because it spares a sub-select per
  row. The pull statements test `t.visibility = 'shared'` outside the
  sub-select that asks their row, and pass the constant `'shared'` to the row,
  so that the sub-select does not depend on the transcript row. The manifest
  key `filter` names both. `TestStatementFiltersFollowTheirRows` (and
  `TestGoBuiltStatementFiltersFollowTheirRows` for the Go-built list) strip
  the SQL comments, find each comparison of the transcript's visibility in the
  scope of each call of the row function, and fail when a declared filter is
  missing on one of the calls, when a pull or global-list statement compares
  the visibility without declaring it, or when the row gains an alternative
  that does not need the fact.
  `t.visibility IN ('public', 'shared')` in the collective's list and
  aggregates narrows the same way.
  That check reads the text of a statement. It cannot read a statement with
  UNION or WITH, or a comparison in another form than `=`, `IN` and `= ANY`.
  Such a statement names in the manifest key `filter_held_by` the test that
  holds its comparisons by its rows on PostgreSQL, with a private transcript
  that a collective approved: `TestPullListsMatchTheReferenceStatements`
  (three pull lists), `TestTranscriptListsFollowTheReadRule` (the list and
  the grouped list of a collective's page) and `TestCollectiveRootPaging` (a
  collective's totals). The check refuses the key on a statement that it can
  read, and the group `access` of `scripts/gate-required-tests.yaml` requires
  the three tests.
- **Transcript association disclosure is separate from content access.** A
  non-owner's detail response filters both `shares` and `enriched_shares` through
  `ListTranscriptCollectivesForViewer`, exactly the accepted association set the
  dedicated endpoint discloses, and the transcript list discloses the same set
  for every row the viewer does not own, batched through
  `ListTranscriptsCollectivesForViewer` (held equal to the single-transcript
  query by the collectives-visibility corpus). Collective visibility and contributor
  discoverability both apply; a withheld association looks absent rather than
  producing an existence-confirming refusal. Owners retain their broader
  pending/current projections and separate attempt-history reads. Share,
  enrichment, disclosure and organization-linked-collective query errors fail
  the read rather than produce successful empty snapshots. On the dedicated
  association endpoint and detail read an unavailable transcript or grant lookup
  is a server failure, not the known-negative 404 used for absent or unreadable
  transcripts. The error-bearing check and the older fail-closed boolean callers
  share one implementation of the transcript read policy. No
  association observation grants permission to pull content.
- **An owner's unshare never leaves `shared` with no live submission.** Live is
  the attempt ledger's meaning: the latest attempt of the pair is `pending` or
  `approved` (a pending one counts, because it grants access the moment it is
  accepted). The unshare withdraws its submission only when that pair is live
  (`withdrawLiveShare`, which releasing a binding an older attach widened uses
  too, in its own transaction under the same publish lock), so a repeat
  withdraws nothing and is a 200; the narrowing rule still applies to it. When
  no live submission remains anywhere, it narrows `shared` to `private` in the
  same actor-attributed transaction, reading liveness from the ledger
  (`TranscriptHasLiveShareAttempt`), never from the derived row. A `public`
  transcript stays public. A narrowing refreshes the attachments that bind the
  transcript, because a pull request's check says whether anyone besides the
  author can read what is attached.
  Sharing to collectives that all hold a live submission already is a
  duplicate and answers 409, except on a `private` transcript: there those
  submissions grant nothing, so the share flips it to `shared` and answers 200
  without opening an attempt. Recovery still checks current accepted membership
  and policy for every requested target; a retained live attempt cannot restore
  authority after membership is revoked. This is a rule of the owner's unshare,
  not of the column: `shared` can still outlive its last live submission through a
  collective's rejection or removal, a member leaving, a pull request detach
  that restores a recorded `shared`, and rows older than this rule.
- **Attaching never changes who can read a transcript.** Attaching a transcript
  to a pull request, by the author's click, a publish that completes a waiting
  request, or the author's `auto_attach_pull_requests` choice, binds it and
  writes nothing to `transcripts` or the share ledger. No access decision for a
  transcript consults an attachment or a repository: `canViewTranscript` (the
  owner, anyone for `public`, members of a collective the transcript is shared
  with, and the owners of a collective it was submitted to) is the one read
  check for the transcript routes. Asking GitHub whether a viewer can read
  a private repository admits them only to that repository's pull request page,
  which shows a bound transcript's title and prompts only to a viewer who can
  open that transcript (the stored digest is narrowed per viewer by
  `digest.Restrict`). The pull request's comment and check show a transcript's
  title and prompts only when anyone can read it; every other attached
  transcript is a row with its author, the commits it traced, and a link to read
  it on village, because Village cannot know who reads a private repository's
  pull request. A preview posts one comment that counts the author's matching
  transcripts and names none of them. The collective's `post_prompts_check`
  gates posting and editing that comment, the attached comment, and the check
  alike. Off refreshes keep previously recorded artifact IDs; explicit detach
  deletes the recorded comment and neutralizes its check regardless of the toggle.
  On refresh, the recorded check's immutable GitHub head is read before reuse,
  so a head that advanced while posting was off gets a new check after re-enable.
  This uses existing attachment rows and GitHub reads, without a migration.
- **Content replacement uses immutable, content-addressed objects.** Publish
  uploads to an owner/transcript/content-hash key, then swaps `blob_key` in the
  same database transaction as the authoritative receipt. A database failure
  deletes only the uncommitted staged object, leaving the prior row and object
  paired. After commit, deletion of the superseded object is best effort and
  cannot invalidate the new durable pairing. Exact replay reuses the current
  content-addressed key without overwriting or deleting it.
- **Legacy re-publish invalidates successor currency.** A validated legacy
  update clears `accepted_request_operation_fingerprint` in the same transaction
  as its metadata replacement. Its separately recomputed content hash therefore
  cannot coexist with stale evidence from an earlier authoritative operation.
- **content_hash updates fire no governance trigger** (WHEN-false), but migration
  031's compatibility fence requires writer marker `1` because identity must stay
  coherent with the encrypted descriptor. The explicit
  `-backfill-content-identity` mode processes all pending rows per invocation and
  validates PostgreSQL, KEK, and S3 authority,
  authenticates ciphertext through the production blob store, and exits without
  starting an HTTP listener.
- **Published associations are not governance events.** The association ledger
  is immutable relationship identity, not a policy axis: publishing it shares
  the authenticated actor transaction with its transcript but adds no audit row
  or event type. Deleting a transcript cascades its associations and their
  association-target annotations; the transcript retract trigger remains the
  sole lifecycle evidence writer.
- **Transcript identity, not `local_id`, resolves annotation discovery.** A
  local session id is unique only within an owner. The list, pull, count, and
  annotation-currency queries all start from the transcript UUID; session and
  entry arms additionally require matching owner ids, association arms require
  `transcript_associations.transcript_id = transcripts.id`, and Village-created
  manual labels use `annotations.target_transcript_id = transcripts.id`. This
  keeps same-local-ID records from crossing owners in lists, counts, or
  skip-gates while still letting a non-owner's label follow the shared transcript
  it actually viewed.
- **Pull authorization is enforced at the query level.** The live pull-surface
  SQL (`ListPullableTranscripts` and the skip-gate's
  `ListPullableTranscriptsByIDs`) encodes `canPullTranscript`'s policy directly
  in the query, keyed on the transcript id (PK), never on `content_hash`. A
  requested id the caller may not pull is simply ABSENT from the result set, so
  the batch skip-gate withholds that id's currency by omission rather than
  emitting a per-id denial or existence oracle.
  `TestPull_AuthorizationEquivalence_RealPostgres` pins the membership
  predicates equal to `canPullTranscript` over the full divergence table (the
  policy matrix itself is owned by the external auth docs), so the pinned places
  (one Go predicate, two membership queries: the pull list and the skip-gate
  batch, plus `CountPullableTranscripts` for count-consistency) cannot drift.
- **A `metadata.session_scope` annotation is neither stored nor served.** Released
  Peasant versions attach one to a session, and it can carry details of the
  author's computer. `UploadAnnotations` leaves the type out and answers
  `skipped` for it, and the manual route refuses it. Every query that lists,
  counts or hashes annotations excludes it, and a new one must do the same. The
  match is exact, because Peasant sends this one constant. Rows stored before
  this rule stay in the table, unserved and unchanged. The manifest lists neither
  those nor what was left out, so a released Peasant offers it again on each push
  and is told `skipped` again.
- **A pull page is cut before its annotations are counted.** The two pull lists
  select the page's transcripts first (`page`) and then count annotations for
  those rows only, in one pass per way an annotation can target a transcript.
  The cost of a page therefore does not grow with its depth or with the number
  of collectives holding a transcript. `annotations.entry_session_id` has no
  index, so `owned_entries` stays `MATERIALIZED`: it reads the entry annotations
  of the page's owners once, where an inlined join may read them once per row.
  The unfiltered list and its total read the caller's own transcripts and the
  shared ones in two arms, never with one `OR`: PostgreSQL can answer that `OR`
  from a hash only while every share the caller has fits in `work_mem`, and
  otherwise searches them all again for each transcript. The arms cannot overlap
  (`owner_id = caller` and `owner_id <> caller`), so nothing is listed twice.
  The by-ids read takes the shares of the requested ids first (`asked`), so its
  cost follows the request and not the caller's shares.
  `TestPullListsHandleABoundedNumberOfRows` bounds the rows each read handles.
  `TestPullListsMatchTheReferenceStatements` holds the rows, order, counts and
  totals equal to the plain statements these replaced.
- **Pull request reads apply one visibility rule over the collective's CURRENT
  repository link.** The transcript pull request list, the list-row summaries,
  and the collective and personal counts read their candidates from one
  statement per page or scope and filter them in one Go function
  (`pullRequestReadable`): a public repository's attachment reaches anyone who
  can read the transcript, and a private repository's reaches only its author
  and the linking collective's members (for this rule a pending join request is
  not membership). Nobody is admitted through GitHub repository access here. On
  the collective reads, "can read the transcript" is the collective's data
  access, which is what decides whether the collective lists the transcript to
  the caller at all, so a viewer it withholds its transcripts from is counted
  zero pull requests. The
  repository's privacy is read through `collective_repositories` at call time,
  as 041 established, so an attachment whose collective or repository link is
  gone has no candidate row and is omitted rather than guessed. Counts cover
  `attached` attachments only and count distinct pull requests. The
  repository picker's `publisher_count` counts distinct owners of transcripts
  with an APPROVED share to that collective whose remote names the repository;
  a pending submission counts nothing. None of these reads stores anything: a
  pull request's title and head branch are read from GitHub when served.
- **A project's transcripts are addressed by `(owner_id, project_hash)`, and the
  boundary refuses anything else.** `ListOwnerProjectShareCandidates` puts both
  ownership and project identity in its WHERE clause, so a row that reaches the
  whole-project contribution route is by construction one the caller may
  contribute; the route then refuses the WHOLE request when the selection names
  an id that is not in that set. Contributing part of a selection while dropping
  the rest would leave the person believing they had contributed all of it.
- **`transcripts.project_path` holds ONE form - the redacted one - and every
  viewer reads it.** The publishing client redacts a local path before it is
  published (the canonical form keeps only the project's own folder, as in
  `/<PATH>/app`), so what reaches this column is already safe to show. Village
  therefore stores exactly that value, keeps no raw column beside it, applies no
  render-time mask, and passes it through `ListOwnerProjectIdentities` (picked by
  the same `published_at DESC, id` rule as `git_remote`) into the display-name
  resolver, which ranks it `override > consented > remote > path > privacy`. The
  consequence is user-visible and deliberate: an owner, a stranger and a
  signed-out reader all see the same project name, and no surface can be made to
  show more or less than another. **The condition that reverses this decision:**
  Village does not police the FORMAT of an inbound `project_path`, because the
  guarantee is enforced at the source rather than at ingest. If a publishing
  client that does not redact is ever admitted to the publish contract, an
  ingest-time refusal becomes necessary, and it must be decided BEFORE that
  client is admitted - a stored raw path cannot be un-disclosed afterwards.
- **sqlc generated code is never hand-edited** (`internal/database/sqlc/`);
  `emit_db_tags: true` exists so hand-built pool queries can use name-addressed
  scanning (`pgx.RowToStructByName`) - SELECT-list/scan-list pairs are a
  forbidden pattern (the `license_id`-returned-null regression class).

## 9. Test-suite invariants

- **Integration tests are hermetic.** Fixture writes to `transcripts` declare
  the system actor - WHERE depends on the package's isolation model: the
  `internal/database` helper (`insertTranscript`) sets it on the CALLER's
  transaction (migration tests run one rolled-back outer tx, so that helper
  must never open its own), while the `internal/handler` helpers
  (`execAsSystem`, `pullInsertTranscript`, `countsInsertTranscript`)
  deliberately own their transactions
  (those suites commit real rows and clean up after). Teardown order: delete
  transcripts as system → delete users (cascade now fires nothing) →
  `purgeAuditRows` LAST (entity deletes re-append `retracted` rows). Teardown
  errors are loud, never `_, _ =` swallowed.
- **Handler UNIT tests never see the triggers** - the `pool == nil` seam runs
  the mock Querier with no database, so fail-closed/audit semantics are
  integration-only-testable; unit tests assert validation, routing, and
  error-mapping.
- **The convergence test's template cache**: `village_conv_base` (001–024,
  content-addressed by a sha256 of the embedded prefix SQL in
  `conv_base_meta`) deliberately persists between runs - the ONE sanctioned
  scratch-DB survivor. The three per-class clones are dropped every run.
- Statements that MUST fail run inside savepoints (`tx.Begin` on a `pgx.Tx`)
  so the outer transaction survives; a fail-closed UPDATE test must actually
  MOVE a governance axis (a same-value update is WHEN-false and passes for the
  wrong reason).

### Prompt attachment grants and derived copies

- The prompts check succeeds only when another person can actually read a bound
  transcript: public visibility, an existing collective owner review grant, or
  an approved contribution with an accepted collective member. A shared label
  alone and a pending membership are insufficient. Grant-query failures stop
  posting rather than producing optimistic success.
- Approval, batch approval, rejection, contribution removal, member departure,
  accepted member addition, open joining and pending-member acceptance
  refresh affected attached checks even when transcript visibility is unchanged.
  Each refresh re-reads lifecycle state under the attachment lock. A batch uses
  one detached completion deadline and deduplicates affected attachments.
- An author's unbound preview still requires a live owned transcript. Bound
  titles, start times and prompt text follow the canonical transcript read grant.
- Transcript deletion locks affected attachment rows and prunes their derived
  digests in the same transaction as row deletion. Every digest writer takes the
  same row lock and restricts its input to live owned transcript IDs, so a late
  GitHub response cannot restore deleted prompt copies in storage. No new state
  or migration is involved. Reposting the captured attached rows also withdraws
  the public text; an empty attachment posts an explicit explanation.
- A failed GitHub edit cannot undo a committed access change or deletion. Local
  reads remain restricted and stored deletion copies remain pruned; an external
  comment can remain stale until GitHub accepts a refresh. The explicit refresh
  action retries that remote work. This is an external service limit, not a
  grant or transaction rollback.
