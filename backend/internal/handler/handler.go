package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/github"
	"github.com/peasant-labs/village/backend/internal/projectname"
	"github.com/peasant-labs/village/backend/internal/scanner"
	"github.com/peasant-labs/village/backend/internal/storage"
)

// defaultContributableRowLimit is how many transcripts one person may have
// before the contribute listing refuses to build a page for them. It is far
// above any real corpus: the route exists to serve everything an owner could
// contribute, and this is the point at which serving everything stops being a
// service to them.
const defaultContributableRowLimit = 10000

type TitlePipeline interface {
	Generate(string, redact.TitleContext) (redact.TitleResult, error)
	Sanitize(string, redact.TitleContext) (redact.TitleResult, error)
}

type Handler struct {
	segmentedReadsMounted bool
	groupedScopes         groupedScopeService
	cfg                   *config.Config
	pool                  *pgxpool.Pool
	queries               Querier
	blobs                 storage.TranscriptBlobStore
	titles                TitlePipeline
	preservationEvaluator observedModelPreservationEvaluator
	provenanceEvaluator   provenancePreservationEvaluator
	// thinkingLevelEvaluator gates thinking_level_v1 advertisement and the
	// level-bearing publish refusal; nil means the cached production verdict.
	thinkingLevelEvaluator thinkingLevelPreservationEvaluator
	scanContent            func([]byte) []string

	// contributionSnapshot holds the concurrency gate and test hooks for the
	// contribution snapshot read. The zero value is ready to use.
	contributionSnapshot contributionSnapshotControl

	// discoveryReadBarrier, when non-nil, is invoked exactly once inside the
	// discovery snapshot transaction after the total-count read and before the
	// page read. Production leaves it nil, so the two reads run back-to-back with
	// no behavioral change. Deterministic concurrency tests set it to commit a
	// competing publish between the two reads and prove the read-only REPEATABLE
	// READ snapshot keeps the count and the returned page describing one database
	// snapshot. It is a synchronization observation point, not an alternate code
	// path: the same count/page/commit statements run whether or not it is set.
	discoveryReadBarrier func()

	// onIntegrityNudge, when non-nil, observes every integrity nudge. It is
	// an observation point for tests, like discoveryReadBarrier: the same
	// statements run whether or not it is set.
	onIntegrityNudge func()
	// onIntegrityCandidates, when non-nil, runs once per background check
	// pass, after the pass lists its candidates and before it reads any of
	// them, so a test can change a transcript's audience in between.
	onIntegrityCandidates func()

	// integrity is the background integrity check, nil when it is off.
	integrity *integrityService

	// uploadLimits bounds a publish sent in parts; nil means the production
	// limits. Tests set small ones.
	uploadLimits *transcriptUploadLimits
	// uploadSweeper removes the parts of uploads that are over, nil in a handler
	// built without the constructors.
	uploadSweeper *uploadSweeper
	// uploadPublishes bounds the uploads being put back together at once; nil
	// means no bound.
	uploadPublishes chan struct{}

	// contentCache is the process-local transcript content cache the positioned
	// reads open generations through. Nil means no caching and no purging, so a
	// handler built without one behaves as it did before the cache existed.
	contentCache *transcriptContentCache

	// projectNames resolves the one display name every surface renders for a
	// project. Its RemoteLabeler seam is filled by the contract module's
	// RemoteLabel, so the rule that turns a raw git remote into a
	// "host:owner/repo" label lives in the contract both Village and Peasant
	// import, and neither keeps a copy of it. A test may substitute its own
	// labeler; nothing else may.
	projectNames projectname.Resolver

	// contributableRowLimit bounds the un-paginated contribute listing
	// (GET /groups/{id}/contributable). That listing is deliberately whole: the
	// surface builds a project tree over it, and a page of it would let someone
	// contribute part of a project while believing they contributed all of it. A
	// bound is still needed, so an owner whose corpus exceeds it is told so
	// instead of being served an answer no browser can render.
	//
	// It is a field rather than a constant so a test can prove the refusal with
	// four rows instead of ten thousand. Production wiring sets it in the
	// constructors below; a handler that never set it refuses to serve the route
	// at all rather than serving an unbounded response.
	contributableRowLimit int
	// Zero selects the 15-second production authority transaction budget.
	// Tests inject a short bound to prove lock wait cancellation and cleanup.
	collectiveAuthorityTimeout time.Duration

	// gh is the GitHub App client backing the collective-repository feature.
	// It is nil when the App is not configured; handlers detect this via
	// githubClient() and respond 501. Tests inject a client pointed at httptest.
	gh *github.Client

	// repoAccess remembers for a short time whether one GitHub account may read
	// one repository, and repoAccessLimiter bounds how often one viewer can make
	// Village ask. Both are in-process and zero-value usable, so nothing has to
	// construct them.
	repoAccess        repositoryAccessCache
	repoAccessLimiter repositoryAccessLimiter

	// pullDetails remembers for a short time the title and head branch GitHub
	// reported for a pull request, so a page viewed again does not ask again.
	// In-process and zero-value usable, like the two above. pullDetailDeadline
	// bounds each read and each response's wait; zero means the shipped
	// pullRequestDetailDeadline, and only a test sets a shorter one.
	pullDetails        pullRequestDetailCache
	pullDetailDeadline time.Duration

	// githubDispatcher is the handling point for each subscribed webhook event
	// type. Production uses noopGitHubDispatcher until the matching, digest, and
	// posting work fills it in; a test injects a recording dispatcher to prove
	// which event reached which method.
	githubDispatcher github.Dispatcher

	// mail is Village's email, nil when the deployment configures none; then
	// setting an address answers 501 and invitations exist in the app only.
	// A test injects one with a fake sender (newMailServiceWith).
	mail *mailService
	// notices tracks invitation emails still being sent after their response.
	notices               sync.WaitGroup
	attachmentWork        sync.WaitGroup
	attachmentWorkMu      sync.Mutex
	attachmentWorkPending map[publishAttachmentKey]*publishAttachmentState
}

func (h *Handler) scanTranscriptContent(content []byte) []string {
	if h.scanContent != nil {
		return h.scanContent(content)
	}
	return scanner.ScanForSecrets(content)
}

// New consumes the single transcript store composed by the runtime. Callers
// that cannot serve transcript bodies pass nil; serving runtime wiring supplies
// exactly one shared instance.
func New(cfg *config.Config, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore) *Handler {
	titles, err := redact.NewTitlePipeline()
	if err != nil {
		panic("construct title safety pipeline: " + err.Error())
	}
	return NewWithTitlePipeline(cfg, pool, blobs, titles)
}

func NewWithTitlePipeline(cfg *config.Config, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore, titles TitlePipeline) *Handler {
	h := &Handler{
		cfg:                    cfg,
		pool:                   pool,
		blobs:                  blobs,
		titles:                 titles,
		preservationEvaluator:  productionObservedModelPreservationEvaluator{},
		provenanceEvaluator:    productionProvenancePreservationEvaluator{},
		thinkingLevelEvaluator: productionThinkingLevelPreservationEvaluator{},
		// The remote-label rule belongs to the contract module, which both
		// Village and Peasant import, so the two render one label for one
		// repository instead of each formatting remotes their own way.
		projectNames:          projectname.Resolver{Label: schema.RemoteLabel},
		scanContent:           scanner.ScanForSecrets,
		contributableRowLimit: defaultContributableRowLimit,
		githubDispatcher:      noopGitHubDispatcher{},
		contentCache:          newTranscriptContentCache(transcriptContentCacheConfig{}),
	}
	// A handler built without a database has no queries rather than queries
	// over a nil pool. authenticate then refuses to confirm any session
	// explicitly (auth-required routes answer 503, optional-auth routes serve
	// the caller anonymously) instead of dereferencing the missing pool.
	if pool != nil {
		h.queries = sqlc.New(pool)
	}

	// The GitHub App is optional. If credentials are absent (or invalid),
	// gh stays nil and the collective-repository endpoints return 501. We log
	// the outcome once at startup rather than failing the whole server.
	gh, err := github.NewClient(github.Config{
		AppID:         cfg.GitHubAppID,
		PrivateKeyPEM: cfg.GitHubAppPrivateKey,
	})
	switch {
	case errors.Is(err, github.ErrNotConfigured):
		log.Println("GitHub App not configured; collective-repository endpoints disabled (set GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY to enable)")
	case err != nil:
		log.Printf("GitHub App config present but invalid; collective-repository endpoints disabled: %v", err)
	default:
		h.gh = gh
		log.Println("GitHub App configured; collective-repository endpoints enabled")
	}

	// A configured App also handles the events it subscribes to: a clicked
	// check-run button, a `/peasant attach` comment, and a push to a pull
	// request that already has an attachment. Without the App the receiver
	// answers 501 and the no-op dispatcher stays in place.
	if h.gh != nil {
		h.githubDispatcher = promptCommandDispatcher{h: h}
	}

	// The webhook receiver needs both the App (to act on events) and the secret
	// (to authenticate GitHub's signature). Either missing leaves the route
	// answering 501, fail-closed.
	if h.gh != nil && cfg.GitHubAppWebhookSecret != "" {
		log.Println("GitHub webhook receiver configured; POST /api/v1/integrations/github/webhook is enabled")
	}

	// Email is optional too. Without it invitations still work in the app.
	h.mail = newMailService(cfg)

	// So is the integrity check. Without it no transcript is checked.
	h.integrity = newIntegrityService(cfg)

	h.uploadSweeper = newUploadSweeper()
	h.uploadPublishes = make(chan struct{}, uploadPublishSlots)

	return h
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

func toPgText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{Valid: false}
	}
	return pgtype.Text{String: s, Valid: true}
}

func toPgTextPtr(s *string) pgtype.Text {
	if s == nil || *s == "" {
		return pgtype.Text{Valid: false}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func toPgTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{Valid: false}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func toPgInt4(v *int32) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{Valid: false}
	}
	return pgtype.Int4{Int32: *v, Valid: true}
}

func toPgInt8(v int64) pgtype.Int8 {
	return pgtype.Int8{Int64: v, Valid: true}
}

func toPgBool(b *bool) pgtype.Bool {
	if b == nil {
		return pgtype.Bool{Valid: false}
	}
	return pgtype.Bool{Bool: *b, Valid: true}
}

func unixMsToTimestamptz(ms *int64) pgtype.Timestamptz {
	if ms == nil || *ms == 0 {
		return pgtype.Timestamptz{Valid: false}
	}
	t := time.UnixMilli(*ms)
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func toPgInt4FromIntPtr(v *int) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{Valid: false}
	}
	return pgtype.Int4{Int32: int32(*v), Valid: true}
}

func toPgInt8FromIntPtr(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{Valid: false}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

func toPgFloat4FromFloat64Ptr(v *float64) pgtype.Float4 {
	if v == nil {
		return pgtype.Float4{Valid: false}
	}
	return pgtype.Float4{Float32: float32(*v), Valid: true}
}

func toPgFloat8(v *float64) pgtype.Float8 {
	if v == nil {
		return pgtype.Float8{Valid: false}
	}
	return pgtype.Float8{Float64: *v, Valid: true}
}

func toPgInt4FromInt(v *int) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{Valid: false}
	}
	return pgtype.Int4{Int32: int32(*v), Valid: true}
}
