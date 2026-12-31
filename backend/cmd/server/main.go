package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/village/backend/internal/backfill"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/contentrepair"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/handler"
	"github.com/peasant-labs/village/backend/internal/router"
	"github.com/peasant-labs/village/backend/internal/storage"
)

var constructObjectStore = storage.NewS3ObjectStore
var startHTTPServing = serve
var evaluatePreservationProofs = handler.EvaluatePreservationProofs
var constructTitlePipeline = redact.NewTitlePipeline
var executeTitleBackfill = func(ctx context.Context, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore, titles *redact.TitlePipeline, mode backfill.TitleBackfillMode) (backfill.TitleBackfillResult, error) {
	job, err := backfill.NewTitleBackfill(pool, blobs, titles, slog.Default(), backfill.DefaultTitleBackfillBatchSize)
	if err != nil {
		return backfill.TitleBackfillResult{}, err
	}
	return job.Run(ctx, mode)
}

var executeOriginBackfill = func(ctx context.Context, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore, mode backfill.OriginBackfillMode) (backfill.OriginBackfillResult, error) {
	job, err := backfill.NewOriginBackfill(pool, blobs, slog.Default(), backfill.DefaultOriginBackfillBatchSize)
	if err != nil {
		return backfill.OriginBackfillResult{}, err
	}
	return job.Run(ctx, mode)
}

func main() {
	godotenv.Load("../.env")
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

// databaseConnectTimeout is how long a start waits for PostgreSQL to answer.
const databaseConnectTimeout = 10 * time.Second

// run starts the selected mode. Its error never quotes DATABASE_URL.
func run(ctx context.Context, args []string) (err error) {
	defer func() { err = withoutConnectionText(err) }()
	selection, err := parseRuntimeSelection(args)
	if err != nil {
		return err
	}
	authority, err := config.LoadAuthority(selection.AuthorityRequirements())
	if err != nil {
		return err
	}
	poolCfg, err := database.PoolConfig(authority.Config.DatabaseURL)
	if err != nil {
		return fmt.Errorf("runtime startup failed because database pool configuration was rejected in run after authority validation; no job or listener started; correct the port and the options of DATABASE_URL, such as sslmode, and retry; the reason is not repeated here because it can quote the user or the password")
	}
	if selection.Mode() == runtimeModePrivateKeyCount {
		return withTranscriptStorage(authority.Config, authority.Keyring, func(blobs storage.TranscriptBlobStore) error {
			return runPrivateKeyCount(ctx, poolCfg, blobs)
		})
	}
	connectCtx, cancel := context.WithTimeout(ctx, databaseConnectTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(connectCtx, poolCfg)
	if err != nil {
		return fmt.Errorf("runtime startup failed because PostgreSQL could not be opened in run after authority validation; no job or listener started; restore database connectivity and retry: %w", err)
	}
	defer pool.Close()
	if err = pool.Ping(connectCtx); err != nil {
		return fmt.Errorf("runtime startup failed because PostgreSQL did not answer in run before migration; no job or listener started; restore database connectivity and retry: %w", err)
	}
	// Repair must never create its own audit destination. A missing ledger or
	// state migration is a precondition failure, not permission to migrate
	// immediately before an operator action.
	// The paged-read check is read-only and is run against a deployed
	// database, so it applies no migration either.
	if selection.Mode() != runtimeModeContentRepair && selection.Mode() != runtimeModePagedReadCheck {
		if err = database.RunMigrations(pool); err != nil {
			return fmt.Errorf("runtime startup failed because database migration failed in run before mode dispatch; no job or listener started; repair the migration precondition and retry: %w", err)
		}
	}
	if selection.Mode() == runtimeModeMigrateOnly {
		return nil
	}
	if selection.Mode() == runtimeModeShareStateCheck {
		// Handled here, beside migrate-only, so it never constructs blob storage
		// or a key authority it has no use for.
		return reportShareStateConsistency(ctx, pool)
	}
	if selection.Mode() == runtimeModePagedReadCheck && !selection.PagedReadCheckOptions().Mode.ReadsContent() {
		return handler.RunPagedReadCensus(ctx, pool, os.Stdout)
	}
	titles, err := constructTitlePipeline()
	if err != nil {
		return fmt.Errorf("runtime startup failed because the title safety pipeline could not be constructed in run before mode dispatch; title writes cannot be safely served and no job or listener started; restore the public redact dependency and restart: %w", err)
	}
	return withTranscriptStorage(authority.Config, authority.Keyring, func(blobs storage.TranscriptBlobStore) error {
		return dispatchRuntime(ctx, selection, authority.Config, authority.Keyring, pool, blobs, titles)
	})
}

// runPrivateKeyCount counts until it is done or the operator stops it. It opens
// the database itself, read-only, and applies no migration. Its lines name the
// database it is connected to, as the open connection reports it, and hold
// nothing else but numbers. Only a run that checked every transcript logs
// "complete".
func runPrivateKeyCount(ctx context.Context, poolCfg *pgxpool.Config, blobs backfill.TranscriptReader) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	// The limit holds for a connection that is opened again later too.
	if limit := poolCfg.ConnConfig.ConnectTimeout; limit == 0 || limit > databaseConnectTimeout {
		poolCfg.ConnConfig.ConnectTimeout = databaseConnectTimeout
	}
	poolCfg.MinConns, poolCfg.MinIdleConns, poolCfg.MaxConns = 0, 0, 1
	refuseWrites(poolCfg)
	logger := slog.Default()
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		logger.Error("private_key_count_incomplete")
		return fmt.Errorf("the private key count did not reach a database; nothing was read: %w", err)
	}
	defer pool.Close()
	host, port, name, err := connectedDatabase(ctx, pool)
	if err != nil {
		logger.Error("private_key_count_incomplete")
		return fmt.Errorf("the private key count did not reach a database; nothing was read: %w", err)
	}
	logger = logger.With("host", host, "port", port, "database", name)
	logger.Info("private_key_count_started")

	result, err := backfill.PrivateKeyCounter{Pool: pool, Blobs: blobs, Logger: logger, Pause: backfill.DefaultPrivateKeyCountPause}.Run(ctx)
	if err != nil {
		logger.Error("private_key_count_incomplete", result.LogAttrs()...)
		return err
	}
	logger.Info("private_key_count_complete", result.LogAttrs()...)
	return nil
}

// refuseWrites makes PostgreSQL refuse every write on the connections of cfg.
func refuseWrites(cfg *pgxpool.Config) {
	afterConnect := cfg.AfterConnect
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		if _, err := conn.Exec(ctx, "SET default_transaction_read_only = on"); err != nil {
			return err
		}
		if afterConnect == nil {
			return nil
		}
		return afterConnect(ctx, conn)
	}
}

// connectedDatabase opens a connection and says where it ended up: the address
// and port of the other end, and the name the server gives its database.
func connectedDatabase(ctx context.Context, pool *pgxpool.Pool) (host, port, name string, err error) {
	ctx, cancel := context.WithTimeout(ctx, databaseConnectTimeout)
	defer cancel()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return "", "", "", err
	}
	defer conn.Release()
	if err := conn.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil {
		return "", "", "", err
	}
	host, port, err = net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if err != nil {
		// A socket on this machine has a path and no port.
		return "local socket", "", name, nil
	}
	return host, port, name, nil
}

func dispatchRuntime(ctx context.Context, selection runtimeSelection, cfg *config.Config, keyring *config.TranscriptKeyring, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore, titles *redact.TitlePipeline) error {
	switch selection.Mode() {
	case runtimeModeContentIdentityBackfill:
		result, err := backfill.ContentIdentity(ctx, pool, blobs)
		if err != nil {
			return err
		}
		if result.Failed > 0 {
			return fmt.Errorf("content identity backfill completed with %d failed rows in run; successful rows remain installed but the operation is incomplete; correct logged row failures and rerun", result.Failed)
		}
		return nil
	case runtimeModeTitleBackfill:
		result, err := executeTitleBackfill(ctx, pool, blobs, titles, selection.TitleBackfillMode())
		slog.Info("title_backfill_complete",
			"mode", selection.TitleBackfillMode().String(),
			"scanned", result.Scanned,
			"unchanged", result.Unchanged,
			"would_update", result.WouldUpdate,
			"updated", result.Updated,
			"derived", result.Derived,
			"sanitized", result.Sanitized,
			"failed", result.Failed)
		return err
	case runtimeModeOriginBackfill:
		result, err := executeOriginBackfill(ctx, pool, blobs, selection.OriginBackfillMode())
		slog.Info("origin_backfill_complete",
			"mode", selection.OriginBackfillMode().String(),
			"scanned", result.Scanned,
			"unchanged", result.Unchanged,
			"would_update", result.WouldUpdate,
			"updated", result.Updated,
			"failed", result.Failed)
		return err
	case runtimeModeRewrap:
		result, err := backfill.Rewrap(ctx, pool, blobs, keyring.ActiveVersion(), selection.RewrapLimit())
		if err != nil {
			return err
		}
		if result.Failed+result.Uncertain > 0 {
			return fmt.Errorf("key rewrap completed with failed=%d uncertain=%d in run; successful rotations remain installed but completion is not certain; repair failures and reconcile uncertain commits before rerun", result.Failed, result.Uncertain)
		}
		return nil
	case runtimeModeSeedCore, runtimeModeSeedPrivacy:
		return runSeedWithCreator(ctx, selection.Mode(), pool, blobs, handler.NewWithTitlePipeline(cfg, pool, blobs, titles))
	case runtimeModeContentRepair:
		return runContentRepair(ctx, os.Stdout, pool, blobs, selection.RepairOptions())
	case runtimeModePagedReadCheck:
		return handler.NewWithTitlePipeline(cfg, pool, blobs, titles).RunPagedReadCheck(ctx, os.Stdout, selection.PagedReadCheckOptions())
	case runtimeModeServe:
		logTranscriptEncryptionAuthorityReady(keyring)
		evaluateAndLogPreservationProofs()
		return startHTTPServing(ctx, cfg, pool, blobs, titles)
	default:
		return errors.New("runtime dispatch failed because parsed mode is unknown in run after authority loading; no job or listener started; use a documented mode")
	}
}

// runContentRepair runs one operator content repair and reports its outcome as
// stable key=value lines on w. An applied repair exits zero. A refusal prints
// the same keys and then fails, so a script or an operator cannot mistake it
// for a repair.
func runContentRepair(ctx context.Context, w io.Writer, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore, opts contentrepair.Options) error {
	deps := contentrepair.Deps{Pool: pool, Queries: sqlc.New(pool), Blobs: blobs, Now: time.Now}
	var outcome contentrepair.Outcome
	var err error
	switch opts.Action {
	case contentrepair.ClearMalformedIdentity:
		outcome, err = contentrepair.Clear(ctx, deps, opts)
	case contentrepair.DeclareUnavailable:
		outcome, err = contentrepair.Declare(ctx, deps, opts)
	case contentrepair.ReplaceThirdValue:
		outcome, err = contentrepair.ReplaceThird(ctx, deps, opts)
	case contentrepair.RestoreAttestedGeneration:
		outcome, err = contentrepair.Restore(ctx, deps, opts)
	default:
		return fmt.Errorf("operator content repair refused action %q in runContentRepair before any database or storage access; no repair was attempted; select one of the documented repair actions", opts.Action)
	}
	return reportContentRepair(w, opts, outcome, err)
}

// reportContentRepair prints the keys of a finished repair and returns the
// error the run ends with. A transcript deleted mid-repair prints
// outcome=transcript_deleted without a phase or failure class, because no
// ledger row exists for it, and still fails.
func reportContentRepair(w io.Writer, opts contentrepair.Options, outcome contentrepair.Outcome, err error) error {
	if errors.Is(err, contentrepair.ErrTranscriptDeleted) {
		fmt.Fprintf(w, "repair_id=%s\ntranscript_id=%s\naction=%s\noutcome=transcript_deleted\n", opts.RepairID, opts.TranscriptID, opts.Action)
		return err
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "repair_id=%s\ntranscript_id=%s\naction=%s\nphase=%s\ncontent_revision=%d\n",
		outcome.RepairID, outcome.TranscriptID, outcome.Action, outcome.Phase, outcome.ContentRevision)
	if outcome.Phase == contentrepair.Refused {
		fmt.Fprintf(w, "failure_class=%s\n", outcome.FailureClass)
		return fmt.Errorf("operator content repair was refused with %s in runContentRepair; the transcript is unchanged and the refusal is recorded under repair ID %s; read the Operator content repair runbook for this failure class", outcome.FailureClass, outcome.RepairID)
	}
	return nil
}

func logTranscriptEncryptionAuthorityReady(keyring *config.TranscriptKeyring) {
	revision := os.Getenv("VILLAGE_BUILD_REVISION")
	if revision == "" {
		revision = "development"
	}
	slog.Info("transcript_encryption_authority_ready",
		"stage", "pre_listener",
		"active_key_version", keyring.ActiveVersion(),
		"revision", revision,
		"meaning", "serving authority and encrypted transcript storage are composed before listener startup")
}

// evaluateAndLogPreservationProofs evaluates the preservation proofs once at
// boot and caches all three verdicts for the process lifetime, then logs the
// outcomes. A failing proof never aborts boot; it only withholds its
// advertisement and refuses matching publishes, so the listener still starts.
func evaluateAndLogPreservationProofs() {
	baseErr, provenanceErr, thinkingLevelErr := evaluatePreservationProofs()
	slog.Info("preservation_proofs_evaluated",
		"base_preservation", preservationProofOutcome(baseErr),
		"provenance_preservation", preservationProofOutcome(provenanceErr),
		"thinking_level_preservation", preservationProofOutcome(thinkingLevelErr),
		"base_error", preservationProofErrorString(baseErr),
		"provenance_error", preservationProofErrorString(provenanceErr),
		"thinking_level_error", preservationProofErrorString(thinkingLevelErr),
		"meaning", "cached preservation verdicts gate capability advertisement and publish refusal without aborting boot")
}

func preservationProofOutcome(err error) string {
	if err != nil {
		return "fail"
	}
	return "pass"
}

func preservationProofErrorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func withTranscriptStorage(cfg *config.Config, keyring *config.TranscriptKeyring, start func(storage.TranscriptBlobStore) error) error {
	objects, err := constructObjectStore(cfg)
	if err != nil {
		return fmt.Errorf("runtime startup failed because object storage composition failed in withTranscriptStorage before mode dispatch; no job or listener started; correct the S3/AWS SDK configuration and retry: %w", err)
	}
	blobs, err := storage.NewEncryptedTranscriptStore(objects, keyring)
	if err != nil {
		return fmt.Errorf("runtime startup failed because encrypted storage composition failed in withTranscriptStorage before mode dispatch; no job or listener started; correct key custody and retry: %w", err)
	}
	return start(blobs)
}

func serve(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore, titles *redact.TitlePipeline) error {
	routes, drain := router.NewWithDrain(cfg, pool, blobs, titles)
	srv := &http.Server{Addr: ":" + cfg.Port, Handler: routes, ReadHeaderTimeout: router.ReadHeaderTimeout, WriteTimeout: handler.PublishResponseWriteTimeout, IdleTimeout: 60 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP serving failed in serve after listener startup; requests are unavailable; repair the listener and restart: %w", err)
		}
		return nil
	case <-signals:
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	// Once requests have stopped, no new background work can start. Give
	// in-flight emails and attachment work time to finish, and stop the
	// integrity check. A check
	// can take longer than this; one cut off here was never recorded, so its
	// attempt is due again once its hold passes and the next start retries it.
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), noticeDrainTimeout)
	defer cancelDrain()
	if err := drain(drainCtx); err != nil {
		slog.Warn("shutdown did not finish background work", "operation", "background_drain", "consequence", "an email, integrity check, or attachment refresh may remain incomplete", "error", err.Error())
	}
	return shutdownErr
}

// noticeDrainTimeout bounds a best-effort drain. Coalesced attachment work can
// outlast it; a later publish or refresh retries interrupted work.
const noticeDrainTimeout = 65 * time.Second

// reportShareStateConsistency compares the derived transcript_shares projection
// against a latest-event fold over the whole ledger and reports the result. It
// writes NOTHING; repair is the separate, deliberate rebuild_transcript_shares().
//
// It exits NON-ZERO when the projection disagrees with the ledger, because a
// silent pass is worthless to CI and to an operator who ran it to find out.
//
// DEPLOYING THIS AS A ONE-SHOT JOB - read before scheduling it:
//   - Restart policy MUST be Never, and the job MUST have no public networking.
//     This platform reads a non-zero exit as a crash and restarts the service,
//     so a checker that correctly exits non-zero on drift would otherwise LOOP,
//     re-reporting the same drift forever. Clone the backend service, strip its
//     networking, set restart to Never.
//   - slog writes to stderr, so the platform tags ordinary INFO lines as errors.
//     A clean run can therefore LOOK like a failure in the log viewer. Read the
//     exit code, not the log colour.
func reportShareStateConsistency(ctx context.Context, pool *pgxpool.Pool) error {
	report, err := backfill.ShareStateConsistency(ctx, pool)
	if err != nil {
		return err
	}
	slog.Info("share_state_consistency_complete",
		"projection_rows", report.ProjectionRows,
		"ledger_pairs", report.LedgerPairs,
		"drift_rows", report.DriftRows,
		"consistent", report.Consistent())
	for _, row := range report.Sample {
		slog.Warn("share_state_drift",
			"transcript_id", uuid.UUID(row.TranscriptID.Bytes).String(),
			"group_id", uuid.UUID(row.GroupID.Bytes).String(),
			"problem", row.Problem,
			"stored_status", row.StoredStatus.String,
			"expected_status", row.ExpectedStatus.String)
	}
	if !report.Consistent() {
		return fmt.Errorf("share-state consistency found %d row(s) where the derived transcript_shares projection disagrees with a latest-event fold over transcript_share_attempts; nothing was changed, because this mode only reports; the ledger is authoritative, so repair by running SELECT rebuild_transcript_shares() in a maintenance window and rerun this check to confirm zero", report.DriftRows)
	}
	return nil
}
