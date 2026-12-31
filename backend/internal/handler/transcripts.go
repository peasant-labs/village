package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/digest"
	"github.com/peasant-labs/village/backend/internal/reponame"
	"github.com/peasant-labs/village/backend/internal/scanner"
	"github.com/peasant-labs/village/backend/internal/sessionorigin"
	"github.com/peasant-labs/village/backend/internal/storage"

	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
)

const transcriptSelectColumns = `t.id, t.owner_id, t.local_id, t.title, t.description, t.visibility,
	t.model_provider, t.model_name, t.harness_version, t.session_start, t.session_end,
	t.turn_count, t.token_count, t.blob_key, t.blob_size_bytes, t.schema_version,
	t.published_at, t.updated_at, t.parent_session_id, t.ingested_at, t.source_file_path,
	t.source_format, t.git_branch, t.git_remote, t.git_worktree, t.project_hash,
	t.project_path, t.project_name, t.tool_call_count, t.subagent_count, t.duration_ms,
	t.subagents, t.diagnostics_warnings, t.diagnostics_partial, t.tokens_in, t.tokens_out,
	t.title_generated, t.outcome, t.files_touched, t.lines_changed, t.retry_loops,
	t.retry_tokens_wasted, t.within_session_reverts, t.signal_density, t.spec_quality_score,
	t.exploration_ratio, t.scope_breadth, t.discovery_turns, t.m2_token_outcome_ratio,
	t.m3_unique_tool_count, t.m4_error_recovery_count, t.m4_consecutive_error_max,
	t.m5_context_utilization_pct, t.m5_peak_context_tokens, t.m5_avg_message_tokens,
	t.m6_output_survival_pct, t.m6_lines_survived, t.m6_lines_total, t.m7_spec_word_count,
	t.m7_spec_has_examples, t.m7_spec_has_constraints, t.computed_at, t.compute_version,
	t.content_hash, t.license_id, t.wrapped_data_key, t.encryption_algorithm, t.key_version,
	t.accepted_request_operation_fingerprint, t.session_origin,
	t.input_submission_count, t.root_session_id, t.session_purpose, t.session_relationships,
	t.publish_metadata_key, t.publish_metadata_hash, t.publish_metadata_size,
	t.conversation_turn_count, t.displayed_turn_count,
	t.content_revision, t.segmented_identity_hash, t.segmented_identity_size, t.content_state,
	t.annotation_identity_revision`

// publishRequest is the v2 nested metadata schema from the local transcript store.
type publishRequest struct {
	SessionID    string   `json:"sessionId"`
	ParentUUID   string   `json:"parentUuid"`
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Visibility   string   `json:"visibility"`
	Tags         []string `json:"tags"`
	ModelHarness string   `json:"modelHarness"`
	Model        string   `json:"model"`
	Version      string   `json:"version"`
	SchemaVer    int      `json:"schemaVersion"`

	Timestamp struct {
		Start    *time.Time `json:"start"`
		End      *time.Time `json:"end"`
		Ingested *int64     `json:"ingested"`
	} `json:"timestamp"`

	TurnCount  *int32 `json:"turnCount"`
	TokenCount *int32 `json:"tokenCount"`

	Source struct {
		FilePath string `json:"filePath"`
		Format   string `json:"format"`
	} `json:"source"`

	Git struct {
		Branch   string `json:"branch"`
		Remote   string `json:"remote"`
		Worktree string `json:"worktree"`
	} `json:"git"`

	Project struct {
		Hash     string `json:"hash"`
		FilePath string `json:"filePath"`
		Name     string `json:"name"`
	} `json:"project"`

	Stats struct {
		ToolCallCount           *int     `json:"toolCallCount"`
		SubagentCount           *int     `json:"subagentCount"`
		DurationMs              *int64   `json:"durationMs"`
		TokensIn                *int64   `json:"tokensIn"`
		TokensOut               *int64   `json:"tokensOut"`
		TitleGenerated          *string  `json:"titleGenerated"`
		Outcome                 *string  `json:"outcome"`
		FilesTouched            *int     `json:"filesTouched"`
		LinesChanged            *int     `json:"linesChanged"`
		RetryLoops              *int     `json:"retryLoops"`
		RetryTokensWasted       *int     `json:"retryTokensWasted"`
		WithinSessionReverts    *int     `json:"withinSessionReverts"`
		SignalDensity           *float64 `json:"signalDensity"`
		SpecQualityScore        *float64 `json:"specQualityScore"`
		ExplorationRatio        *float64 `json:"explorationRatio"`
		ScopeBreadth            *int     `json:"scopeBreadth"`
		DiscoveryTurns          *int     `json:"discoveryTurns"`
		M2TokenOutcomeRatio     *float64 `json:"m2TokenOutcomeRatio"`
		M3UniqueToolCount       *int     `json:"m3UniqueToolCount"`
		M4ErrorRecoveryCount    *int     `json:"m4ErrorRecoveryCount"`
		M4ConsecutiveErrorMax   *int     `json:"m4ConsecutiveErrorMax"`
		M5ContextUtilizationPct *float64 `json:"m5ContextUtilizationPct"`
		M5PeakContextTokens     *int     `json:"m5PeakContextTokens"`
		M5AvgMessageTokens      *int     `json:"m5AvgMessageTokens"`
		M6OutputSurvivalPct     *float64 `json:"m6OutputSurvivalPct"`
		M6LinesSurvived         *int     `json:"m6LinesSurvived"`
		M6LinesTotal            *int     `json:"m6LinesTotal"`
		M7SpecWordCount         *int     `json:"m7SpecWordCount"`
		M7SpecHasExamples       *bool    `json:"m7SpecHasExamples"`
		M7SpecHasConstraints    *bool    `json:"m7SpecHasConstraints"`
		ComputedAt              *int64   `json:"computedAt"`
		ComputeVersion          *int     `json:"computeVersion"`
	} `json:"stats"`

	Subagents   json.RawMessage `json:"subagents"`
	Diagnostics struct {
		Warnings json.RawMessage `json:"warnings"`
		Partial  *bool           `json:"partial"`
	} `json:"diagnostics"`
}

type stagedObjectCleanupError struct {
	key        string
	saveErr    error
	cleanupErr error
}

func (err *stagedObjectCleanupError) Error() string {
	return fmt.Sprintf("save transcript while staging replacement object %q: %v; deleting only the uncommitted staged object also failed: %v; the prior database row and object remain current and readable, and an operator may remove the orphaned staged object", err.key, err.saveErr, err.cleanupErr)
}

func (err *stagedObjectCleanupError) Unwrap() []error {
	return []error{err.saveErr, err.cleanupErr}
}

func publishSaveErrorMessage(err error, exposeStagedObjectKey bool) string {
	var cleanupErr *stagedObjectCleanupError
	if errors.As(err, &cleanupErr) {
		if !exposeStagedObjectKey {
			return "Failed to save transcript: staged-object cleanup evidence was logged; operator cleanup and a publish retry are required"
		}
		return "Failed to save transcript: " + cleanupErr.Error()
	}
	return "Failed to save transcript"
}

// Publish multipart buffers are nested from the outer request to the metadata
// document, and each layer has a distinct job:
//
//   - maxPublishRequestBytes bounds the whole multipart request (metadata plus
//     transcript file plus multipart overhead) so an oversized body is refused
//     before it is parsed.
//   - maxPublishMultipartMemoryBytes is the multipart parser's memory budget.
//     Non-file form values (the metadata document) must fit in that budget plus
//     Go's own 10 MiB non-file reserve, so it must be at least the metadata
//     document cap or the metadata never reaches the scan below; file parts
//     larger than the budget spill to disk instead of being held in memory.
//   - maxPublishMetadataBytes is the authoritative publish metadata document
//     cap the scan enforces on the extracted part.
const (
	maxPublishRequestBytes         = 256 << 20
	maxPublishMultipartMemoryBytes = 128 << 20
	maxPublishMetadataBytes        = 128 << 20
	maxPublishMetadataDepth        = 64
)

// RegisterPublishRoutes mounts the single and batch publish routes behind the
// session check. The router mounts publishing only through this method, so a
// test that mounts it drives the same route, middleware and handler a
// publishing client reaches.
func (h *Handler) RegisterPublishRoutes(r chi.Router) {
	r.With(h.AuthRequired).Post(MountPattern(schemaRoute.VillagePublishTranscript), publishBodyReadDeadline(http.HandlerFunc(h.PublishTranscript)).ServeHTTP)
	// Batch publishing is a declared authenticated stub: it answers 501 without
	// reading a body, so its progress wrapper takes effect once the handler does.
	r.With(h.AuthRequired).Post(MountPattern(schemaRoute.VillagePublishTranscriptBatch), publishBodyReadDeadline(http.HandlerFunc(h.PublishBatch)).ServeHTTP)
}

func (h *Handler) PublishTranscript(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPublishRequestBytes)
	if err := r.ParseMultipartForm(maxPublishMultipartMemoryBytes); err != nil {
		refreshPublishResponseWriteDeadline(w, PublishResponseWriteTimeout)
		status, message := classifyPublishBodyError(err)
		writeError(w, status, message)
		return
	}
	refreshPublishResponseWriteDeadline(w, PublishResponseWriteTimeout)
	defer r.MultipartForm.RemoveAll()

	var metadata []byte
	if values := r.MultipartForm.Value["metadata"]; len(values) == 1 {
		metadata = []byte(values[0])
	}
	h.publishDocuments(w, r, metadata, func() (sentTranscript, error) {
		file, header, err := r.FormFile("transcript_file")
		if err != nil {
			return sentTranscript{}, errPublishTranscriptMissing
		}
		defer file.Close()
		// Read one byte past the general transcript content boundary so an oversized
		// file is refused by the boundary rather than silently truncated. The same
		// contentWireLimitBytes bounds stored reads. The header has the full size.
		content, err := io.ReadAll(io.LimitReader(file, (contentWireLimitBytes)+1))
		if err != nil {
			return sentTranscript{}, err
		}
		sent := sentTranscript{content: content, size: header.Size}
		if sent.size > contentWireLimitBytes {
			// The refusal names the limit that applies, and the unread parts that
			// decide it may lie past the bytes just read.
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return sentTranscript{}, err
			}
			if sent.unreadParts, err = streamCarriesRetainedUnknown(file); err != nil {
				return sentTranscript{}, err
			}
		}
		return sent, nil
	}, nil)
}

// errPublishTranscriptMissing is a publish that carries no transcript document.
var errPublishTranscriptMissing = errors.New("publish has no transcript document")

// sentTranscript is the transcript document of one publish.
type sentTranscript struct {
	// content is the document, cut one byte past the general limit.
	content []byte
	// size is how many bytes were sent.
	size int64
	// unreadParts reports retained unread parts in a document over the general
	// limit. The content boundary finds them in any other.
	unreadParts bool
}

// publishDocuments runs one publish over its two documents and answers the
// request. Every way to send a publish ends here, so the way the bytes arrived
// changes no check, no receipt and no refusal, only the last sentence of a "too
// large" answer. readTranscript is called once, after the metadata is accepted.
// closeUpload, when it is not nil, ends the upload
// the documents came from. It runs in the transaction that stores the
// transcript, so an upload that ended meanwhile stops the publish: it answers
// errUploadEnded, and the client gets a 404.
func (h *Handler) publishDocuments(w http.ResponseWriter, r *http.Request, metadata []byte, readTranscript func() (sentTranscript, error), closeUpload func(context.Context, Querier) error) {
	user := GetUser(r.Context())
	if len(metadata) == 0 {
		writeError(w, http.StatusBadRequest, "Missing metadata field")
		return
	}
	// Scan the bounded extracted part, never the multipart wrapper, before the
	// legacy key normalizer or map decoder can collapse duplicate keys.
	if err := schema.ScanRawJSONDocument(metadata, schema.RawJSONPathPolicy{MaxDocumentBytes: maxPublishMetadataBytes, MaxDocumentDepth: maxPublishMetadataDepth}); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid metadata JSON in PublishTranscript before normalization; nothing was written; repair the metadata part and retry: "+err.Error())
		return
	}

	// Migrate the metadata wire surface: a transitional CLI may still
	// emit the legacy model.modelHarness / model.provider key — normalize it to
	// model.harness (key + value) before decode + enforcement so both surfaces
	// (this metadata field and the TranscriptContent envelope) speak harness.
	metaBytes := normalizeMetadataHarnessKey(metadata)
	var metadataObject map[string]json.RawMessage
	if err := json.Unmarshal(metaBytes, &metadataObject); err != nil || metadataObject == nil {
		writeError(w, http.StatusBadRequest, "Invalid metadata JSON")
		return
	}
	if identity, ok := metadataObject["identity"]; ok {
		var identityObject map[string]json.RawMessage
		if json.Unmarshal(identity, &identityObject) == nil {
			var sessionID string
			_ = json.Unmarshal(identityObject["sessionId"], &sessionID)
			if sessionID == "" {
				writeError(w, http.StatusBadRequest, "sessionId is required")
				return
			}
		}
	}

	authoritativeReq, authoritativeErr := schema.DecodeAuthoritativePublishMetadataRaw(metadata)
	legacyErr := schema.ValidatePublishRequest(metaBytes)
	authoritative := authoritativeErr == nil
	if _, successor := metadataObject["contentHash"]; successor && authoritativeErr != nil {
		writeError(w, http.StatusUnprocessableEntity, "metadata failed schema validation: "+authoritativeErr.Error())
		return
	}
	if !authoritative && legacyErr != nil {
		writeError(w, http.StatusUnprocessableEntity, "metadata failed schema validation: authoritative: "+authoritativeErr.Error()+"; legacy compatibility: "+legacyErr.Error())
		return
	}
	var req schema.PublishRequest
	// publishMetadata is the validated authoritative request as Village stores
	// it beside the content, client included; a legacy publish stores none.
	var publishMetadata []byte
	if authoritative {
		projected, stored, err := projectAuthoritativePublish(authoritativeReq)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Village validated the authoritative metadata but could not map it to persistence; retry after upgrading Village")
			return
		}
		req, publishMetadata = projected, stored
	} else {
		if err := json.Unmarshal(metaBytes, &req); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid legacy metadata JSON")
			return
		}
		// The byte-frozen legacy contract does not define
		// stats.conversationTurnCount, so nothing validated a value found here
		// (a JSON null would read as absent, a negative number as a count). Only
		// the authoritative decoder enforces the field, so only an authoritative
		// publish stores it; a legacy publish stores none (SQL NULL, unmeasured).
		req.Stats.ConversationTurnCount = nil
	}

	// Session identity is a handler-owned precondition with a field-level error.
	if req.Identity.SessionID == "" {
		writeError(w, http.StatusBadRequest, "sessionId is required")
		return
	}
	// Enforce the schema module's embedded PublishRequest contract as the sole,
	// fail-closed gate for required model fields: SchemaModelInfo.required
	// declares [harness, model] and SchemaPublishRequest.required declares [model],
	// so an absent/empty harness or model is rejected here as a documented
	// schema-layer 422. A nil validator means the embedded contract could not be
	// compiled, so reject rather than accepting an unvalidated publish.
	v := payloadValidator()
	if v == nil {
		writeError(w, http.StatusServiceUnavailable, "publish validation unavailable")
		return
	}
	if !authoritative {
		if err := v.ValidatePublish(metaBytes); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "metadata failed schema validation: "+err.Error())
			return
		}
	}
	// Project identity is a handler-owned precondition, checked here because the
	// published contract cannot: its top level does not require the project object
	// to be present at all. Refused before any blob is read or written.
	if err := validatePublishProjectIdentity(req); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	h.sanitizeGeneratedTitle(&req)

	schemaVersion := strconv.Itoa(req.Identity.SchemaVersion)
	if schemaVersion == "0" {
		schemaVersion = "2"
	}

	sent, err := readTranscript()
	if errors.Is(err, errPublishTranscriptMissing) {
		writeError(w, http.StatusBadRequest, "Missing transcript_file")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to read file")
		return
	}
	content := sent.content
	// An out-of-menu sessionOrigin declaration is refused here, before the
	// first content decode would turn the documented 400 into a 422.
	if err := refuseOutOfMenuSessionOrigin(content); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The harness-aware content boundary owns "this content cannot be preserved"
	// (409) before the durable graph decode below, which owns raw-shape
	// disagreements (422). Keeping the boundary first preserves the published
	// producer classifications it already pins.
	if err := requireSupportedContentForHarness(content, string(req.Model.Harness), h.preservationProof(), h.provenanceProof(), h.thinkingLevelProof()); err != nil {
		var tooLarge *contentTooLargeError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusConflict, publishTooLargeMessage(sent.size, tooLarge.unreadParts || sent.unreadParts, closeUpload != nil))
			return
		}
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	durableDetail, err := decodePublicationDetail(content)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	var authoritativeMetadata *schema.AuthoritativePublishRequest
	if authoritative {
		authoritativeMetadata = &authoritativeReq
	}
	if err := validatePublicationGraphMirrors(durableDetail, &req, authoritativeMetadata); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// Prepare the durable query projection before any external side effect.
	graphParams := sqlc.CreateTranscriptParams{}
	if err := installPublicationGraph(&graphParams, durableDetail); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	issues, err := h.scanRetainedUnknown(durableDetail)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	issues = append(issues, h.scanTranscriptContent(content)...)
	if len(issues) > 0 {
		writeError(w, http.StatusUnprocessableEntity, scanner.FormatScanErrors(issues))
		return
	}
	servedHash := schema.ComputeTranscriptContentHash(content)
	candidateIdentity, err := storage.NewContentIdentity(string(servedHash), int64(len(content)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Transcript publication could not establish the replacement identity before storage; no transcript was changed; retry after checking the publication service")
		return
	}

	// Who drove this session: the producer's declaration when it made one, the
	// one shared classifier over the accepted bytes when it did not. Discovery
	// collapses agent-driven sessions out of root-level lists; every other value
	// is listed normally. An out-of-menu declaration is refused here, before
	// anything is written.
	publishedOrigin, err := resolvePublishedSessionOrigin(r.Context(), content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var fingerprint schema.PublishRequestFingerprint
	if authoritative {
		if servedHash != authoritativeReq.ContentHash {
			writeError(w, http.StatusUnprocessableEntity, "transcript content hash does not match transcript_file; recompute contentHash from the exact uploaded bytes and retry")
			return
		}
		operation, err := schema.CanonicalizePublishRequest(authoritativeReq)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "metadata failed schema validation: "+err.Error())
			return
		}
		fingerprint, err = schema.FingerprintPublishOperation(operation)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "metadata failed schema validation: "+err.Error())
			return
		}
	}

	ownerPgID := user.PgID()
	var transcript sqlc.Transcript
	var appliedAssociations []schema.PublishedAssociation
	var isUpdate bool
	var candidate storage.BlobDescriptor
	var candidateMetadata *storage.MetadataObject
	var candidateID pgtype.UUID
	var candidateWritten bool
	var superseded storage.BlobDescriptor
	var supersededMetadata *storage.MetadataObject
	var hasSuperseded bool
	// replayed is an exact fingerprint replay: nothing was written.
	var replayed bool
	// A republish narrows a non-private transcript to private before replacing
	// its content (the private-before-write rule), and puts the visibility it
	// found back afterwards: in the receipt's own transaction when the
	// replacement succeeds, and in a compensating transaction when it definitely
	// failed. Only an ambiguous commit leaves the narrowing in place, because
	// nothing can tell whether the restore committed with it; private is the
	// fail-safe answer. The narrowing does not guard the new bytes (nothing can
	// read them before the receipt pairs them with the row); what this handler
	// owes is that the audience comes back.
	//
	// narrowedFrom is the visibility the narrowing read under the row lock, or ""
	// when nothing was narrowed. audienceLeftPrivate records that the restore may
	// not have happened, so the failure response can say what the owner can do.
	//
	// The narrowing is a visibility change the publish hook cannot notice:
	// nothing new is accepted for the attachment and the head has not moved, so
	// the hook returns without rebuilding the digest. The attachments that bind
	// this transcript therefore get the same repost an owner's own visibility
	// change gets, whatever the outcome, because a refresh that ran while the
	// transcript was briefly private has already withdrawn it from the digest.
	var narrowedFrom string
	var narrowedID pgtype.UUID
	var narrowedRepo string
	var audienceLeftPrivate bool
	// republishedID is the transcript a republish may have replaced, set before
	// its first write so every outcome, including an ambiguous commit, drops
	// its cached content.
	var republishedID pgtype.UUID
	responseWritten := false
	err = h.withPublishLocks(r.Context(), ownerPgID, string(req.Identity.SessionID), req.Git.Associations, func(conn *pgxpool.Conn) error {
		lockedQueries := h.queries
		if conn != nil {
			lockedQueries = sqlc.New(conn)
		}
		existingID, probeErr := lockedQueries.GetTranscriptIDByOwnerAndLocalID(r.Context(), sqlc.GetTranscriptIDByOwnerAndLocalIDParams{
			OwnerID: ownerPgID,
			LocalID: string(req.Identity.SessionID),
		})

		// Publish identity is SOURCE-keyed: the probe above matched on (owner, the
		// client's local session id), so re-publishing the same local id reuses the
		// existing row (update) while a different local id is always a new row. The
		// transcript CONTENT is never consulted for identity: two byte-identical
		// payloads under different local ids are distinct rows (forks), and content_hash
		// is a plain value-only column, never an idempotency key.
		isUpdate = probeErr == nil
		if conn != nil && probeErr != nil && !errors.Is(probeErr, pgx.ErrNoRows) {
			return fmt.Errorf("probe transcript source identity: %w", probeErr)
		}
		var transcriptID pgtype.UUID
		operation := "create"
		var persistence transactionResult
		var predecessor publishPredecessor
		if isUpdate {
			operation = "republish"
			transcriptID = existingID
			republishedID = existingID
		} else {
			transcriptID = toPgUUID(uuid.New())
		}

		// Validate association conflicts while their narrow advisory locks are held
		// and BEFORE replacing the canonical blob. The final DB transaction repeats
		// this check as the constraint-backed mutation boundary; the session locks make
		// concurrent application publishes observe the same canonical binding.
		if len(req.Git.Associations) > 0 {
			preflightTranscriptID := pgtype.UUID{}
			if isUpdate {
				preflightTranscriptID = existingID
			}
			if err := h.inTxAsOnConn(r.Context(), conn, ownerPgID, func(q Querier) error {
				_, err := validatePublishedAssociationBindings(r.Context(), q, ownerPgID, preflightTranscriptID, req.Git.Associations)
				return err
			}); err != nil {
				if errors.Is(err, ErrAssociationBinding) {
					writeError(w, http.StatusUnprocessableEntity, err.Error())
					responseWritten = true
					return nil
				}
				return fmt.Errorf("validate association publish: %w", err)
			}
		}

		if h.blobs == nil {
			writeError(w, http.StatusServiceUnavailable, "Encrypted transcript storage is unavailable because the blob store was not composed before handler.PublishTranscript; no transcript was written; configure key custody and object storage, then restart and retry")
			responseWritten = true
			return nil
		}
		if isUpdate {
			current, currentErr := lockedQueries.GetTranscriptByID(r.Context(), transcriptID)
			if currentErr != nil {
				return fmt.Errorf("republish descriptor load failed before candidate write: %w", currentErr)
			}
			if authoritative && current.AcceptedRequestOperationFingerprint.Valid && current.AcceptedRequestOperationFingerprint.String == fingerprint.String() {
				appliedAssociations, currentErr = readPublishedAssociations(r.Context(), lockedQueries, transcriptID)
				if currentErr != nil {
					return currentErr
				}
				if closeUpload != nil {
					currentErr = h.inTxAsOnConn(r.Context(), conn, ownerPgID, func(q Querier) error { return closeUpload(r.Context(), q) })
					if errors.Is(currentErr, errUploadEnded) {
						writeError(w, http.StatusNotFound, uploadNotFoundMessage)
						responseWritten = true
						return nil
					}
					if currentErr != nil {
						return currentErr
					}
				}
				transcript = current
				replayed = true
				return nil
			}
			predecessor, currentErr = h.classifyPredecessor(r.Context(), lockedQueries, current, candidateIdentity)
			if currentErr != nil {
				if writePublishRevisionRefusal(w, currentErr, "") {
					responseWritten = true
					return nil
				}
				return currentErr
			}
			if current.Visibility != dbVisibilityPrivate {
				narrowedRepo = reponame.NormalizeRemote(current.GitRemote.String)
				// The narrowing, the replacement that restores, and the
				// compensating restore each run detached from the request, on a
				// deadline of their own. A client that hangs up in the middle of a
				// statement would otherwise make pgx close the connection that
				// holds the publish lock, and the audience could not be restored
				// on it. The object write between them stays on the request.
				narrowCtx, cancelNarrow := republishDetachedContext(r.Context())
				defer cancelNarrow()
				narrowErr := h.inTxAsOnConn(narrowCtx, conn, ownerPgID, func(q Querier) error {
					var err error
					narrowedFrom, err = narrowForRepublish(narrowCtx, q, existingID)
					return err
				})
				// A narrowing whose commit could not be confirmed may still have
				// committed, so it is refreshed on the way out like any other.
				narrowedID = existingID
				if narrowErr != nil {
					audienceLeftPrivate = narrowedFrom != ""
					return fmt.Errorf("narrow transcript before encrypted content replacement: %w", narrowErr)
				}
			}
		}
		descriptor, identity, metadataObject, err := h.blobs.WriteGeneration(r.Context(), uuid.UUID(transcriptID.Bytes), content, publishMetadata)
		if err != nil {
			// Nothing is referenced, so this failure is definite: the narrowing
			// is the only thing that committed, and it is undone. A body the
			// failed metadata upload could not remove is reported by its key.
			cleanupOperation := cleanupCreateCandidate
			if isUpdate {
				cleanupOperation = cleanupRepublishCandidate
			}
			emitUncommittedWriteReconciliation(cleanupOperation, transcriptID, err)
			audienceLeftPrivate = !h.restoreRepublishAudience(r.Context(), conn, ownerPgID, transcriptID, narrowedFrom)
			writeError(w, http.StatusInternalServerError, "Encrypted transcript write failed before database persistence; no transcript content was committed; verify key custody and object storage, then retry"+republishAudienceNote(narrowedFrom, audienceLeftPrivate))
			responseWritten = true
			return nil
		}
		candidate, candidateMetadata, candidateID, candidateWritten = descriptor, metadataObject, transcriptID, true
		blobKey := string(descriptor.ObjectKey())

		blobSize := int64(len(content))

		// Use mapper to convert schema.PublishRequest to DB params
		params := schemaToTranscriptParams(req, blobKey, blobSize, schemaVersion, publishedOrigin)
		params.InputSubmissionCount = graphParams.InputSubmissionCount
		params.RootSessionID = graphParams.RootSessionID
		params.SessionPurpose = graphParams.SessionPurpose
		params.SessionRelationships = graphParams.SessionRelationships
		params.ID = transcriptID
		params.OwnerID = ownerPgID
		params.LocalID = string(req.Identity.SessionID)

		// Normalize nil JSONB to null
		if len(params.Subagents) == 0 {
			params.Subagents = nil
		}
		if len(params.DiagnosticsWarnings) == 0 {
			params.DiagnosticsWarnings = nil
		}

		if isUpdate {
			republishParams := sqlc.UpdateTranscriptByOwnerAndLocalIDParams{
				OwnerID:                 ownerPgID,
				LocalID:                 string(req.Identity.SessionID),
				Title:                   params.Title,
				Description:             params.Description,
				Visibility:              params.Visibility,
				ModelProvider:           params.ModelProvider,
				ModelName:               params.ModelName,
				HarnessVersion:          params.HarnessVersion,
				SessionStart:            params.SessionStart,
				SessionEnd:              params.SessionEnd,
				TurnCount:               params.TurnCount,
				TokenCount:              params.TokenCount,
				BlobKey:                 params.BlobKey,
				BlobSizeBytes:           params.BlobSizeBytes,
				SchemaVersion:           params.SchemaVersion,
				ParentSessionID:         params.ParentSessionID,
				IngestedAt:              params.IngestedAt,
				SourceFilePath:          params.SourceFilePath,
				SourceFormat:            params.SourceFormat,
				GitBranch:               params.GitBranch,
				GitRemote:               params.GitRemote,
				GitWorktree:             params.GitWorktree,
				ProjectHash:             params.ProjectHash,
				ProjectPath:             params.ProjectPath,
				ProjectName:             params.ProjectName,
				ToolCallCount:           params.ToolCallCount,
				SubagentCount:           params.SubagentCount,
				DurationMs:              params.DurationMs,
				Subagents:               params.Subagents,
				DiagnosticsWarnings:     params.DiagnosticsWarnings,
				DiagnosticsPartial:      params.DiagnosticsPartial,
				TokensIn:                params.TokensIn,
				TokensOut:               params.TokensOut,
				TitleGenerated:          params.TitleGenerated,
				Outcome:                 params.Outcome,
				FilesTouched:            params.FilesTouched,
				LinesChanged:            params.LinesChanged,
				RetryLoops:              params.RetryLoops,
				RetryTokensWasted:       params.RetryTokensWasted,
				WithinSessionReverts:    params.WithinSessionReverts,
				SignalDensity:           params.SignalDensity,
				SpecQualityScore:        params.SpecQualityScore,
				ExplorationRatio:        params.ExplorationRatio,
				ScopeBreadth:            params.ScopeBreadth,
				DiscoveryTurns:          params.DiscoveryTurns,
				M2TokenOutcomeRatio:     params.M2TokenOutcomeRatio,
				M3UniqueToolCount:       params.M3UniqueToolCount,
				M4ErrorRecoveryCount:    params.M4ErrorRecoveryCount,
				M4ConsecutiveErrorMax:   params.M4ConsecutiveErrorMax,
				M5ContextUtilizationPct: params.M5ContextUtilizationPct,
				M5PeakContextTokens:     params.M5PeakContextTokens,
				M5AvgMessageTokens:      params.M5AvgMessageTokens,
				M6OutputSurvivalPct:     params.M6OutputSurvivalPct,
				M6LinesSurvived:         params.M6LinesSurvived,
				M6LinesTotal:            params.M6LinesTotal,
				M7SpecWordCount:         params.M7SpecWordCount,
				M7SpecHasExamples:       params.M7SpecHasExamples,
				M7SpecHasConstraints:    params.M7SpecHasConstraints,
				ComputedAt:              params.ComputedAt,
				ComputeVersion:          params.ComputeVersion,
				LicenseID:               params.LicenseID,
				ContentHash:             pgtype.Text{String: string(identity.Hash()), Valid: true},
				WrappedDataKey:          descriptor.WrappedDEK(),
				EncryptionAlgorithm:     string(descriptor.Algorithm()),
				KeyVersion:              int32(descriptor.KeyVersion()),
				SessionOrigin:           params.SessionOrigin,
				InputSubmissionCount:    params.InputSubmissionCount,
				ConversationTurnCount:   params.ConversationTurnCount,
				RootSessionID:           params.RootSessionID,
				SessionPurpose:          params.SessionPurpose,
				SessionRelationships:    params.SessionRelationships,
			}
			// One txn, actor = the publisher: pin the governance axes from the LOCKED
			// pre-image (the visibility the narrowing removed is put back here, so
			// the receipt and the audience commit together; an absent CLI license
			// preserves the current one), then update. The migration-026 trigger
			// records the restore as visibility_changed, or as governance_changed
			// when the license moved in the same update.
			// A replacement that carries a restore is detached like the
			// narrowing, with a deadline that starts now rather than before the
			// object write. One that restores nothing stays on the request, as a
			// first publish does.
			replaceCtx := r.Context()
			if narrowedFrom != "" {
				var cancelReplace context.CancelFunc
				replaceCtx, cancelReplace = republishDetachedContext(r.Context())
				defer cancelReplace()
			}
			persistence = h.inEncryptedTxAsOnConn(replaceCtx, conn, ownerPgID, func(q Querier) error {
				if lockErr := q.LockPublishOwner(replaceCtx, ownerPgID); lockErr != nil {
					return fmt.Errorf("lock the publisher's account before its transcript: %w", lockErr)
				}
				locked, lockErr := q.GetTranscriptByIDForUpdate(replaceCtx, existingID)
				if errors.Is(lockErr, pgx.ErrNoRows) {
					return errGenerationGone
				}
				if lockErr != nil {
					return lockErr
				}
				if closeUpload != nil {
					if err := closeUpload(replaceCtx, q); err != nil {
						return err
					}
				}
				oldIdentity, lockErr := h.lockedPredecessor(r.Context(), predecessor, locked, identity)
				if lockErr != nil {
					return lockErr
				}
				nextRevision := locked.ContentRevision
				if !predecessor.baseline {
					if lockErr := installPredecessor(replaceCtx, q, &locked, oldIdentity); lockErr != nil {
						return lockErr
					}
					storedIdentity, known, lockErr := establishedRevisionIdentity(locked)
					if lockErr != nil {
						return lockErr
					}
					if !known {
						return errDivergentRevision
					}
					nextRevision, lockErr = nextContentRevision(locked.ContentRevision, storedIdentity, identity)
					if lockErr != nil {
						return lockErr
					}
				}
				superseded, lockErr = descriptorFromTranscript(locked)
				if lockErr != nil {
					return lockErr
				}
				supersededMetadata, lockErr = metadataObjectFromTranscript(locked)
				if lockErr != nil {
					return lockErr
				}
				hasSuperseded = true
				republishParams.ContentRevision = nextRevision
				republishParams.ExpectedID = locked.ID
				republishParams.ExpectedBlobKey = locked.BlobKey
				republishParams.ExpectedWrappedDataKey = locked.WrappedDataKey
				republishParams.ExpectedEncryptionAlgorithm = locked.EncryptionAlgorithm
				republishParams.ExpectedKeyVersion = locked.KeyVersion
				republishParams.ExpectedContentRevision = locked.ContentRevision
				republishParams.ExpectedContentHash = locked.ContentHash
				republishParams.ExpectedBlobSizeBytes = locked.BlobSizeBytes
				republishParams.ExpectedSegmentedIdentityHash = locked.SegmentedIdentityHash
				republishParams.ExpectedSegmentedIdentitySize = locked.SegmentedIdentitySize
				if pinErr := pinRepublishGovernance(replaceCtx, q, existingID, &republishParams, narrowedFrom); pinErr != nil {
					return pinErr
				}
				pinRepublishOwnerText(locked, &republishParams)
				newAssociations, associationErr := validatePublishedAssociationBindings(replaceCtx, q, ownerPgID, existingID, req.Git.Associations)
				if associationErr != nil {
					return associationErr
				}
				var txErr error
				transcript, txErr = q.UpdateTranscriptByOwnerAndLocalID(replaceCtx, republishParams)
				if errors.Is(txErr, pgx.ErrNoRows) {
					return errPreImageMoved
				}
				if txErr != nil {
					return txErr
				}
				if err := insertPublishedAssociationBindings(replaceCtx, q, ownerPgID, transcript.ID, newAssociations); err != nil {
					return err
				}
				if err := setPublishMetadataObject(replaceCtx, q, transcript.ID, candidateMetadata); err != nil {
					return err
				}
				if authoritative {
					return finalizeAuthoritativePublish(replaceCtx, q, transcript.ID, servedHash, fingerprint, req.Git.Commits, &appliedAssociations)
				}
				if err := q.SetAcceptedRequestOperationFingerprint(replaceCtx, sqlc.SetAcceptedRequestOperationFingerprintParams{ID: transcript.ID, AcceptedRequestOperationFingerprint: pgtype.Text{Valid: false}}); err != nil {
					return fmt.Errorf("clear authoritative fingerprint during legacy republish: %w", err)
				}
				return persistCommits(replaceCtx, q, transcript.ID, req.Git.Commits)
			})
		} else {
			createParams := sqlc.CreateTranscriptParams{
				ID:                      transcriptID,
				OwnerID:                 ownerPgID,
				LocalID:                 string(req.Identity.SessionID),
				Title:                   params.Title,
				Description:             params.Description,
				Visibility:              params.Visibility,
				ModelProvider:           params.ModelProvider,
				ModelName:               params.ModelName,
				HarnessVersion:          params.HarnessVersion,
				SessionStart:            params.SessionStart,
				SessionEnd:              params.SessionEnd,
				TurnCount:               params.TurnCount,
				TokenCount:              params.TokenCount,
				BlobKey:                 params.BlobKey,
				BlobSizeBytes:           params.BlobSizeBytes,
				SchemaVersion:           params.SchemaVersion,
				ParentSessionID:         params.ParentSessionID,
				IngestedAt:              params.IngestedAt,
				SourceFilePath:          params.SourceFilePath,
				SourceFormat:            params.SourceFormat,
				GitBranch:               params.GitBranch,
				GitRemote:               params.GitRemote,
				GitWorktree:             params.GitWorktree,
				ProjectHash:             params.ProjectHash,
				ProjectPath:             params.ProjectPath,
				ProjectName:             params.ProjectName,
				ToolCallCount:           params.ToolCallCount,
				SubagentCount:           params.SubagentCount,
				DurationMs:              params.DurationMs,
				Subagents:               params.Subagents,
				DiagnosticsWarnings:     params.DiagnosticsWarnings,
				DiagnosticsPartial:      params.DiagnosticsPartial,
				TokensIn:                params.TokensIn,
				TokensOut:               params.TokensOut,
				TitleGenerated:          params.TitleGenerated,
				Outcome:                 params.Outcome,
				FilesTouched:            params.FilesTouched,
				LinesChanged:            params.LinesChanged,
				RetryLoops:              params.RetryLoops,
				RetryTokensWasted:       params.RetryTokensWasted,
				WithinSessionReverts:    params.WithinSessionReverts,
				SignalDensity:           params.SignalDensity,
				SpecQualityScore:        params.SpecQualityScore,
				ExplorationRatio:        params.ExplorationRatio,
				ScopeBreadth:            params.ScopeBreadth,
				DiscoveryTurns:          params.DiscoveryTurns,
				M2TokenOutcomeRatio:     params.M2TokenOutcomeRatio,
				M3UniqueToolCount:       params.M3UniqueToolCount,
				M4ErrorRecoveryCount:    params.M4ErrorRecoveryCount,
				M4ConsecutiveErrorMax:   params.M4ConsecutiveErrorMax,
				M5ContextUtilizationPct: params.M5ContextUtilizationPct,
				M5PeakContextTokens:     params.M5PeakContextTokens,
				M5AvgMessageTokens:      params.M5AvgMessageTokens,
				M6OutputSurvivalPct:     params.M6OutputSurvivalPct,
				M6LinesSurvived:         params.M6LinesSurvived,
				M6LinesTotal:            params.M6LinesTotal,
				M7SpecWordCount:         params.M7SpecWordCount,
				M7SpecHasExamples:       params.M7SpecHasExamples,
				M7SpecHasConstraints:    params.M7SpecHasConstraints,
				ComputedAt:              params.ComputedAt,
				ComputeVersion:          params.ComputeVersion,
				LicenseID:               params.LicenseID,
				ContentHash:             pgtype.Text{String: string(identity.Hash()), Valid: true},
				WrappedDataKey:          descriptor.WrappedDEK(),
				EncryptionAlgorithm:     string(descriptor.Algorithm()),
				KeyVersion:              int32(descriptor.KeyVersion()),
				SessionOrigin:           params.SessionOrigin,
				InputSubmissionCount:    params.InputSubmissionCount,
				ConversationTurnCount:   params.ConversationTurnCount,
				RootSessionID:           params.RootSessionID,
				SessionPurpose:          params.SessionPurpose,
				SessionRelationships:    params.SessionRelationships,
			}
			// One txn, actor = the publisher; the migration-026 AFTER INSERT trigger
			// appends the 'published' snapshot — there is no application audit writer.
			persistence = h.inEncryptedTxAsOnConn(r.Context(), conn, ownerPgID, func(q Querier) error {
				if err := q.LockPublishOwner(r.Context(), ownerPgID); err != nil {
					return fmt.Errorf("lock the publisher's account before its upload: %w", err)
				}
				if closeUpload != nil {
					if err := closeUpload(r.Context(), q); err != nil {
						return err
					}
				}
				newAssociations, associationErr := validatePublishedAssociationBindings(r.Context(), q, ownerPgID, pgtype.UUID{}, req.Git.Associations)
				if associationErr != nil {
					return associationErr
				}
				var txErr error
				transcript, txErr = q.CreateTranscript(r.Context(), createParams)
				if txErr != nil {
					return txErr
				}
				// A session whose flagged copy this publisher deleted starts out
				// flagged. A republish keeps its own history instead.
				if err := q.InheritIntegrityTombstone(r.Context(), sqlc.InheritIntegrityTombstoneParams{TranscriptID: transcript.ID, OwnerID: ownerPgID, LocalID: createParams.LocalID}); err != nil {
					return fmt.Errorf("inherit the integrity flag of a deleted copy: %w", err)
				}
				if err := insertPublishedAssociationBindings(r.Context(), q, ownerPgID, transcript.ID, newAssociations); err != nil {
					return err
				}
				if err := setPublishMetadataObject(r.Context(), q, transcript.ID, candidateMetadata); err != nil {
					return err
				}
				if authoritative {
					return finalizeAuthoritativePublish(r.Context(), q, transcript.ID, servedHash, fingerprint, req.Git.Commits, &appliedAssociations)
				}
				return persistCommits(r.Context(), q, transcript.ID, req.Git.Commits)
			})
		}
		err = persistence.Err
		switch {
		case persistence.Err != nil && persistence.Completion == TransactionKnownRollback:
			// The replacement is known not to have committed, so neither did the
			// restore it carried: put the audience back on its own.
			audienceLeftPrivate = !h.restoreRepublishAudience(r.Context(), conn, ownerPgID, transcriptID, narrowedFrom)
		case persistence.Completion == TransactionCommitAmbiguous:
			// The restore committed if the replacement did; nobody can tell
			// which, so the transcript is left as private as it may now be.
			audienceLeftPrivate = narrowedFrom != ""
		}
		decision := cleanupDecision(operation, persistence.Completion, persistence.Err == nil)
		if decision.DeleteCandidate && candidateWritten {
			cleanupOperation := cleanupCreateCandidate
			if isUpdate {
				cleanupOperation = cleanupRepublishCandidate
			}
			if retained, cleanupErr := h.deleteGenerationForCleanup(r.Context(), cleanupOperation, candidateID, candidate, candidateMetadata, persistence.Completion); cleanupErr != nil {
				err = &stagedObjectCleanupError{key: string(retained), saveErr: persistence.Err, cleanupErr: cleanupErr}
			}
			candidateWritten = false
		} else if decision.Reconcile && candidateWritten {
			emitBlobReconciliation(operation, candidateID, candidate, persistence.Completion)
			emitMetadataReconciliation(operation, candidateID, candidateMetadata, persistence.Completion)
			if hasSuperseded {
				emitBlobReconciliation(operation, candidateID, superseded, persistence.Completion)
				emitMetadataReconciliation(operation, candidateID, supersededMetadata, persistence.Completion)
			}
			candidateWritten = false
		}
		if err != nil {
			if errors.Is(err, ErrAssociationBinding) {
				writeError(w, http.StatusUnprocessableEntity, err.Error()+republishAudienceNote(narrowedFrom, audienceLeftPrivate))
				responseWritten = true
				return nil
			}
			if errors.Is(err, errUploadEnded) {
				writeError(w, http.StatusNotFound, uploadNotFoundMessage+republishAudienceNote(narrowedFrom, audienceLeftPrivate))
				responseWritten = true
				return nil
			}
			if writePublishRevisionRefusal(w, err, republishAudienceNote(narrowedFrom, audienceLeftPrivate)) {
				responseWritten = true
				return nil
			}
			return fmt.Errorf("save encrypted transcript and publication state atomically: %w", err)
		}
		if decision.DeleteSuperseded && hasSuperseded {
			_, _ = h.deleteGenerationForCleanup(r.Context(), cleanupRepublishSuperseded, transcript.ID, superseded, supersededMetadata, TransactionCommitted)
		}

		return nil
	})
	// The republish may have replaced the stored generation, so nothing cached
	// for the transcript is trusted, whatever this handler answers.
	h.purgeTranscriptContent(republishedID, purgePublish)
	// A republish narrows the transcript before replacing its content. Whether
	// the visibility it found was put back (the usual case) or the transcript
	// was left private (an ambiguous commit, or a restore that itself failed),
	// the attachments that advertise it are refreshed on the way out, whatever
	// this handler answers: a retry that finds the transcript already private
	// narrows nothing and would never repost them, and a refresh that ran while
	// it was briefly private has already dropped it from the digest.
	//
	// Schedule both operations together on return: completion runs first, and
	// the narrowing refresh sees the state completion left behind.
	var completionRepo string
	defer func() {
		if completionRepo != "" || narrowedFrom != "" {
			repo := completionRepo
			if repo == "" {
				repo = narrowedRepo
			}
			h.startPublishAttachmentWork(r.Context(), ownerPgID, repo, completionRepo != "", narrowedID, narrowedFrom != "")
		}
	}()
	if err != nil {
		if candidateWritten {
			emitBlobReconciliation("publish", candidateID, candidate, TransactionCommitAmbiguous)
			emitMetadataReconciliation("publish", candidateID, candidateMetadata, TransactionCommitAmbiguous)
		}
		writeError(w, http.StatusInternalServerError, publishSaveErrorMessage(err, authoritative)+republishAudienceNote(narrowedFrom, audienceLeftPrivate))
		return
	}
	if responseWritten {
		return
	}
	if !replayed {
		h.nudgeIntegrity()
	}

	// The transcript is stored, so it can complete a waiting request or refresh
	// an attachment for the same repository without a second click. A failure
	// here must not fail the publish: the transcript is already durable, and the
	// next push or a Refresh retries the attachment work.
	completionRepo = reponame.NormalizeRemote(transcript.GitRemote.String)
	// Note: Tags are not part of schema.PublishRequest in the new wire format
	// Tags linking is deferred to a future enhancement

	status := http.StatusCreated
	if isUpdate {
		status = http.StatusOK
	}
	if !authoritative {
		tags, _ := h.queries.GetTranscriptTags(r.Context(), transcript.ID)
		parents, err := h.resolveParentTranscriptsOf(r.Context(), GetUser(r.Context()), []sqlc.Transcript{transcript})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "The transcript was published, but its parent session could not be resolved for the response; read the transcript again")
			return
		}
		writeJSON(w, status, map[string]any{"transcript": publishTranscriptResponse(transcript).withParent(parents.of(transcript.ID)), "tags": tags})
		return
	}
	transcriptID, err := schema.NewTranscriptID(uuid.UUID(transcript.ID.Bytes).String())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to construct authoritative publish response")
		return
	}
	response := schema.AuthoritativePublishResponse{
		TranscriptID:                transcriptID,
		TranscriptURL:               transcriptFrontendURL(h.cfg.FrontendURL, transcriptID),
		Visibility:                  schemaVisibility(transcript.Visibility),
		ContentHash:                 servedHash,
		RequestOperationFingerprint: fingerprint,
		Applied: schema.PublishAppliedState{
			License:          pgLicense(transcript.LicenseID),
			Associations:     appliedAssociations,
			NormalizedValues: schema.PublishNormalizedValues{RootHarness: schema.Harness(transcript.ModelProvider), EntryHarnesses: publishedEntryHarnesses(req.Entries), DerivedTitle: pgTextPointer(transcript.Title), Visibility: schemaVisibility(transcript.Visibility), SchemaVersion: transcript.SchemaVersion},
		},
		BlobKey: transcript.BlobKey, BlobSizeBytes: transcript.BlobSizeBytes.Int64,
		PublishedAt: transcript.PublishedAt.Time.UnixMilli(), UpdatedAt: transcript.UpdatedAt.Time.UnixMilli(), Created: !isUpdate,
	}
	if err := response.Validate(); err != nil {
		writeError(w, http.StatusInternalServerError, "Village persisted the publication but could not construct a complete authoritative receipt; retry the publish to read the accepted state")
		return
	}
	writeJSON(w, status, response)
}

// republishDetachedTimeout bounds each republish transaction that runs
// detached from the request: the narrowing, a replacement that carries a
// restore, and the compensating restore. Each gets its own deadline, started
// when that transaction starts. They are detached because a client that hangs
// up must not be able to take the audience with it.
const republishDetachedTimeout = 30 * time.Second

// republishDetachedContext is the context one of those transactions runs on.
func republishDetachedContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), republishDetachedTimeout)
}

// restoreRepublishAudience puts back the visibility a republish narrowed away,
// after the replacement failed definitely: nothing was staged, or the
// replacement transaction is known to have rolled back. It runs in a
// transaction of its own on the connection that still holds the publish locks,
// so no other publish, owner edit or share of this transcript can interleave.
//
// It reports whether the transcript's audience is back. A restore that fails
// leaves the transcript private, which is the fail-safe direction: the failure
// is logged, and the response tells the owner how to put the audience back.
func (h *Handler) restoreRepublishAudience(ctx context.Context, conn *pgxpool.Conn, owner, id pgtype.UUID, narrowedFrom string) bool {
	if narrowedFrom == "" {
		return true
	}
	restoreCtx, cancel := republishDetachedContext(ctx)
	defer cancel()
	if err := h.inTxAsOnConn(restoreCtx, conn, owner, func(q Querier) error {
		return restoreNarrowedVisibility(restoreCtx, q, id, narrowedFrom)
	}); err != nil {
		slog.Error("republish_audience_restore_failed",
			"transcript_id", uuidFromPg(id).String(),
			"narrowed_from", narrowedFrom,
			"meaning", "a republish that failed made the transcript private and could not restore its visibility, so it stays private",
			"remediation", "the owner shares it again to its collectives or sets its visibility",
			"error", err)
		return false
	}
	return true
}

// republishAudienceNote is appended to a failed republish's answer when the
// transcript may have been left private, so the owner is told what may have
// changed and the one action that puts that audience back, rather than finding
// out from a collective member.
func republishAudienceNote(narrowedFrom string, leftPrivate bool) string {
	if narrowedFrom == "" || !leftPrivate {
		return ""
	}
	remedy := "set its visibility to " + narrowedFrom + " to restore who can read it"
	if narrowedFrom == dbVisibilityShared {
		remedy = "share it again to the same collectives to give them their access back"
	}
	return "; the transcript was made private before its content was replaced and may not have been returned to " +
		narrowedFrom + " visibility, so it may now be private: " + remedy
}

func finalizeAuthoritativePublish(ctx context.Context, q Querier, transcriptID pgtype.UUID, contentHash schema.TranscriptContentHash, fingerprint schema.PublishRequestFingerprint, commits []schema.CommitInfo, associations *[]schema.PublishedAssociation) error {
	if err := q.SetTranscriptContentHash(ctx, sqlc.SetTranscriptContentHashParams{ID: transcriptID, ContentHash: pgtype.Text{String: contentHash.String(), Valid: true}}); err != nil {
		return fmt.Errorf("persist authoritative content hash: %w", err)
	}
	if err := q.SetAcceptedRequestOperationFingerprint(ctx, sqlc.SetAcceptedRequestOperationFingerprintParams{ID: transcriptID, AcceptedRequestOperationFingerprint: pgtype.Text{String: fingerprint.String(), Valid: true}}); err != nil {
		return fmt.Errorf("persist accepted publish fingerprint: %w", err)
	}
	if err := persistCommits(ctx, q, transcriptID, commits); err != nil {
		return fmt.Errorf("persist authoritative commit set: %w", err)
	}
	rows, err := readPublishedAssociations(ctx, q, transcriptID)
	if err != nil {
		return err
	}
	*associations = rows
	return nil
}

func readPublishedAssociations(ctx context.Context, q Querier, transcriptID pgtype.UUID) ([]schema.PublishedAssociation, error) {
	rows, err := q.ListTranscriptAssociationsByTranscript(ctx, transcriptID)
	if err != nil {
		return nil, fmt.Errorf("read complete authoritative association set: %w", err)
	}
	result := make([]schema.PublishedAssociation, 0, len(rows))
	for _, row := range rows {
		id, err := schema.NewAssociationID(row.AssociationID)
		if err != nil {
			return nil, fmt.Errorf("read stored association identity: %w", err)
		}
		result = append(result, schema.PublishedAssociation{ID: id, ObservedCommitHash: row.ObservedCommitSha})
	}
	return result, nil
}

func transcriptFrontendURL(base string, id schema.TranscriptID) string {
	return strings.TrimRight(base, "/") + "/transcripts/" + url.PathEscape(id.String())
}

func pgLicense(value pgtype.Text) *schema.License {
	if !value.Valid {
		return nil
	}
	license := schema.License(value.String)
	return &license
}

func pgTextPointer(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

func schemaVisibility(value string) schema.Visibility {
	if value == dbVisibilityShared {
		return schema.VisibilityGroup
	}
	return schema.Visibility(value)
}

func publishedEntryHarnesses(entries []schema.SessionEntry) []schema.Harness {
	seen := map[schema.Harness]struct{}{}
	result := make([]schema.Harness, 0)
	for _, entry := range entries {
		if _, ok := seen[entry.Harness]; ok {
			continue
		}
		seen[entry.Harness] = struct{}{}
		result = append(result, entry.Harness)
	}
	return result
}

func (h *Handler) PublishBatch(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, "Batch publish coming soon")
}

func (h *Handler) GetTranscript(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	transcript, err := h.queries.GetTranscriptByID(r.Context(), toPgUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			visible, lookupErr := h.retractedTranscriptVisible(r.Context(), toPgUUID(id), GetUser(r.Context()))
			if lookupErr != nil {
				writeError(w, http.StatusInternalServerError, "Cannot determine transcript availability because the database lookup failed; retry the request.")
				return
			}
			if visible {
				writeRetractedTranscript(w)
				return
			}
			writeError(w, http.StatusNotFound, "Transcript not found")
		} else {
			writeError(w, http.StatusInternalServerError, "Cannot read transcript detail because the database lookup failed. No availability decision was made; retry the lookup.")
		}
		return
	}

	user := GetUser(r.Context())
	allowed, err := h.transcriptViewAccess(r.Context(), user, transcript)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot determine transcript access because a database grant lookup failed. No availability decision was made; retry the lookup.")
		return
	}
	if !allowed {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}

	tags, _ := h.queries.GetTranscriptTags(r.Context(), transcript.ID)
	shares, err := h.queries.ListTranscriptShares(r.Context(), transcript.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot read transcript associations because the database lookup failed. No complete detail was returned; retry the transcript lookup.")
		return
	}
	// The owner as this viewer may see them. A failed visibility read refuses the
	// detail rather than guessing either way. Organization logins can identify a
	// person, so an anonymous owner lists none.
	owner, err := h.resolvePublicOwner(r.Context(), user, transcript.OwnerID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot read the transcript owner because the profile visibility lookup failed. No detail was returned; retry the transcript lookup.")
		return
	}
	ownerOrgs := []sqlc.ListUserVisibleOrgsRow{}
	if owner.IsProfile() {
		if orgs, err := h.queries.ListUserVisibleOrgs(r.Context(), transcript.OwnerID); err == nil {
			ownerOrgs = orgs
		}
	}
	attestationRows, _ := h.queries.ListTranscriptAttestations(r.Context(), transcript.ID)
	attestations, err := h.attestationsForViewer(r.Context(), user, attestationRows)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot read the transcript's attesters because the profile visibility lookup failed. No detail was returned; retry the transcript lookup.")
		return
	}

	// Enrich shares with acceptance_mode
	enrichedShares, err := h.queries.ListSharesByTranscriptIDs(r.Context(), []pgtype.UUID{transcript.ID})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot read enriched transcript associations because the database lookup failed. No complete detail was returned; retry the transcript lookup.")
		return
	}
	// The owner retains their pending and historical submissions. Every other
	// viewer gets exactly the accepted association set disclosed by the dedicated
	// endpoint, including its contributor opt-in and collective visibility gates.
	if user == nil || transcript.OwnerID != user.PgID() {
		visible, err := h.queries.ListTranscriptCollectivesForViewer(r.Context(), sqlc.ListTranscriptCollectivesForViewerParams{
			TranscriptID:  transcript.ID,
			UserID:        viewerID(user),
			ViewerIsOwner: false,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Cannot determine the disclosed transcript associations because the database lookup failed. No complete detail was returned; retry the transcript lookup.")
			return
		}
		allowed := make(map[pgtype.UUID]bool, len(visible))
		for _, row := range visible {
			allowed[row.ID] = true
		}
		disclosedShares := make([]sqlc.ListTranscriptSharesRow, 0, len(visible))
		for _, row := range shares {
			if allowed[row.GroupID] {
				disclosedShares = append(disclosedShares, row)
			}
		}
		disclosedEnriched := make([]sqlc.ListSharesByTranscriptIDsRow, 0, len(visible))
		for _, row := range enrichedShares {
			if allowed[row.GroupID] {
				disclosedEnriched = append(disclosedEnriched, row)
			}
		}
		shares, enrichedShares = disclosedShares, disclosedEnriched
	}

	identity := projectIdentityKey{OwnerID: transcript.OwnerID, ProjectHash: transcript.ProjectHash}
	resolved := h.resolveProjectIdentities(r.Context(), []projectIdentityKey{identity})[identity]

	navigation, err := h.relationshipNavigation(r.Context(), user, transcript)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	parents, err := h.resolveParentTranscriptsOf(r.Context(), user, []sqlc.Transcript{transcript})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot resolve the transcript's parent session because a database lookup failed. No detail was returned; retry the transcript lookup.")
		return
	}
	response := map[string]any{
		"transcript":      detailTranscriptResponse(transcript, resolved).withParent(parents.of(transcript.ID)).withholdRepository(owner),
		"tags":            tags,
		"shares":          shares,
		"enriched_shares": enrichedShares,
		"owner":           owner,
		"owner_orgs":      ownerOrgs,
		"attestations":    attestations,
	}
	if len(navigation) > 0 {
		response["relationshipNavigation"] = navigation
	}
	// Only a caller transcriptViewAccess admitted reaches here, so integrity
	// tests no visibility of its own.
	integrity, err := h.servedIntegrity(r.Context(), transcript)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot read the transcript's integrity status because the database lookup failed. No detail was returned; retry the transcript lookup.")
		return
	}
	if integrity != nil {
		response["integrity"] = integrity
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) GetTranscriptContent(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	transcript, err := h.queries.GetTranscriptByID(r.Context(), toPgUUID(id))
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}

	user := GetUser(r.Context())
	if !h.canViewTranscript(r.Context(), user, transcript) {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}

	if refuseUnavailableTranscript(w, transcript) {
		return
	}

	readResult, err := h.readEncryptedTranscript(r.Context(), transcript, "", func(fresh sqlc.Transcript) bool {
		return h.canViewTranscript(r.Context(), user, fresh)
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	raw := readResult.Plaintext

	// Migrate-on-read: normalize legacy/older decrypted transcript content to
	// the current SessionDetailPayload shape. The display contract always serves
	// the durable TranscriptContent envelope (contractVersion/kind/sessionDetail);
	// the migrated payload is its sessionDetail. A shape-compatible stored blob is
	// already canonical and is served byte-for-byte; a normalized payload is
	// re-stamped, installed, and served in the envelope.
	prepared, err := contentResponseBody(r.Context(), raw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// servedHash names the generation the body comes from: the stored identity
	// of the generation that was read, or the identity a rewrite installed. A
	// pending identity names none.
	var servedHash storage.ContentHash
	if loaded, err := identityFromTranscript(readResult.Row); err == nil {
		if _, known := loaded.Known(); known {
			servedHash = readResult.Identity.Hash()
		}
	}
	response := prepared.body
	if prepared.rewrite {
		installed, err := h.rewriteCanonicalTranscript(r.Context(), readResult.Row, readResult.Identity, response, sniffShape(raw))
		if err != nil {
			if prepared.requiresPersistence {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			log.Printf("canonical_transcript_rewrite_retryable transcript_id=%s stage=persist error=%v", uuidFromPg(readResult.Row.ID), err)
		} else if installed != nil {
			servedHash = installed.Hash()
			h.nudgeIntegrity()
		}
	}
	if prepared.encodeError != nil {
		log.Printf("canonical_transcript_rewrite_retryable transcript_id=%s stage=encode error=%v", uuidFromPg(readResult.Row.ID), prepared.encodeError)
	}

	// The envelope carries no owner, so the repository identity of an owner
	// who is anonymous to this viewer is left out of it here.
	owner, err := h.resolvePublicOwner(r.Context(), user, transcript.OwnerID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot read the transcript owner because the profile visibility lookup failed. No content was served; retry the request.")
		return
	}
	if !owner.IsProfile() {
		response, err = withholdContentRepository(response)
		if err != nil {
			writeContentRepositoryUnreadable(w)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if servedHash != "" {
		w.Header().Set(contentHashHeader, string(servedHash))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(response)
}

type preparedContentResponse struct {
	body                []byte
	rewrite             bool
	requiresPersistence bool
	encodeError         error
}

// contentResponseBody computes the whole-document response without changing storage.
func contentResponseBody(ctx context.Context, raw []byte) (preparedContentResponse, error) {
	payload, rewrite, err := defaultContentMigrator.Migrate(ctx, raw)
	if err != nil {
		return preparedContentResponse{}, err
	}
	if err := validateObservedModelValues(payload); err != nil {
		return preparedContentResponse{}, err
	}
	if err := validateThinkingLevelValues(payload); err != nil {
		return preparedContentResponse{}, err
	}
	result := preparedContentResponse{body: raw}
	if !rewrite {
		return result, nil
	}
	encoded, err := encodeCanonicalTranscript(payload)
	if err == nil {
		result.body, result.rewrite = encoded, true
		result.requiresPersistence = len(schema.RequiredContentCapabilities(*payload)) != 0
		return result, nil
	}
	if errors.Is(err, errCanonicalRewriteTooLarge) {
		result.body, err = originalContentEnvelope(raw)
		return result, err
	}
	if payload.RetainedUnknown != nil || payload.Diagnostics != nil {
		return preparedContentResponse{}, errors.New("Stored retained transcript failed canonical validation during read repair; no content was served or rewritten; republish valid canonical content and retry")
	}
	result.encodeError = err
	result.body, err = marshalTranscriptContentEnvelope(currentContractVersion, payload)
	return result, err
}

// errRewriteRaceLost rolls back a rewrite transaction whose compare-and-swap
// matched no row; it never leaves rewriteCanonicalTranscript.
var errRewriteRaceLost = errors.New("canonical transcript rewrite lost the compare-and-swap to another writer")

// rewriteCanonicalTranscript installs canonical as the transcript's new
// generation when the row still holds the generation the caller read. The
// metadata object, when the row has one, is decrypted under the old data key
// and written again beside the new body under the fresh one. replacedShape is
// the shape of the generation being replaced, so the rewrite record says
// whether it was legacy JSONL. source is the identity authenticated by the
// read that produced canonical. installed is the new identity, or nil when
// the pre-image moved and nothing was installed.
func (h *Handler) rewriteCanonicalTranscript(ctx context.Context, row sqlc.Transcript, source storage.ContentIdentity, canonical []byte, replacedShape EnvelopeShape) (*storage.ContentIdentity, error) {
	var installed *storage.ContentIdentity
	_, err := h.withTryPublishLock(ctx, row.OwnerID, row.LocalID, func(conn *pgxpool.Conn) error {
		var rewriteErr error
		installed, rewriteErr = h.rewriteCanonicalTranscriptLocked(ctx, conn, row, source, canonical, replacedShape)
		return rewriteErr
	})
	return installed, err
}

func (h *Handler) rewriteCanonicalTranscriptLocked(ctx context.Context, conn *pgxpool.Conn, row sqlc.Transcript, source storage.ContentIdentity, canonical []byte, replacedShape EnvelopeShape) (*storage.ContentIdentity, error) {
	oldDescriptor, err := descriptorFromTranscript(row)
	if err != nil {
		return nil, err
	}
	if h.blobs == nil {
		return nil, fmt.Errorf("canonical transcript rewrite failed because encrypted blob storage was not composed in handler.rewriteCanonicalTranscript before migrate-on-read persistence; the old generation remains authoritative and the response was withheld to avoid claiming a durable preservation Village cannot complete; configure key custody and object storage, restart Village, then retry")
	}
	unlock := defaultRewriteLocks.Lock(string(oldDescriptor.ObjectKey()))
	defer unlock()
	queries := h.queries
	if conn != nil {
		queries = sqlc.New(conn)
	}
	current, err := queries.GetTranscriptByID(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("canonical transcript rewrite failed because the current database descriptor could not be reloaded in handler.rewriteCanonicalTranscript after migration and before immutable replacement; the old generation remains authoritative and no response was served; restore PostgreSQL access, then retry: %w", err)
	}
	currentDescriptor, err := descriptorFromTranscript(current)
	if err != nil {
		return nil, err
	}
	if !descriptorsEqual(oldDescriptor, currentDescriptor) {
		// Another request already installed a canonical immutable generation. The
		// caller's payload came from the authenticated old generation and the
		// compare-before-write prevents it from overwriting the winner, so this is
		// a successful no-op rather than a rewrite failure.
		return nil, nil
	}
	oldMetadata, err := metadataObjectFromTranscript(current)
	if err != nil {
		return nil, err
	}
	var metadata []byte
	if oldMetadata != nil {
		metadata, err = h.blobs.ReadMetadata(ctx, uuidFromPg(row.ID), oldDescriptor, *oldMetadata)
		if err != nil {
			return nil, fmt.Errorf("canonical transcript rewrite failed because the publish metadata of the current generation could not be read in handler.rewriteCanonicalTranscript before immutable replacement; the old generation remains authoritative and nothing was written; restore key custody and object storage, then retry: %w", err)
		}
	}
	predecessor, err := h.classifyPredecessor(ctx, queries, current, storage.ContentIdentity{})
	if err != nil {
		if errors.Is(err, errPreImageDiverged) {
			return nil, nil
		}
		return nil, err
	}
	if predecessor.baseline {
		// Optional read repair cannot replace a generation that disappeared
		// after the reader obtained its bytes.
		return nil, nil
	}
	if !equalContentIdentity(predecessor.identity, source) {
		// A pending row can still name the same descriptor after an
		// out-of-band overwrite. The transformed bytes came from source, not
		// the object we just classified, so neither generation may be replaced.
		return nil, nil
	}
	replacedIdentity, _ := identityFromTranscript(current)
	newDescriptor, identity, newMetadata, err := h.blobs.WriteGeneration(ctx, uuidFromPg(row.ID), canonical, metadata)
	if err != nil {
		emitUncommittedWriteReconciliation(cleanupRewriteCandidate, row.ID, err)
		return nil, fmt.Errorf("canonical transcript rewrite failed because encrypted object storage rejected the replacement in handler.rewriteCanonicalTranscript after typed migration; the old generation remains authoritative and no response was served; restore key custody and object storage, then retry: %w", err)
	}
	systemID, err := uuid.Parse(database.SystemActorID)
	if err != nil {
		return nil, fmt.Errorf("canonical transcript rewrite failed because the reserved system actor could not be parsed in handler.rewriteCanonicalTranscript before database installation; the candidate ciphertext may require reconciliation and no response was served; correct database.SystemActorID and retry: %w", err)
	}
	// A compare-and-swap that matches no row means another writer moved the
	// descriptor after the reload. The transaction rolls back at once, so
	// nothing else runs in it and the candidate is a known rollback.
	result := h.inEncryptedTxAsOnConn(ctx, conn, toPgUUID(systemID), func(q Querier) error {
		locked, err := q.GetTranscriptByIDForUpdate(ctx, row.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errRewriteRaceLost
		}
		if err != nil {
			return err
		}
		if locked.PublishMetadataKey != current.PublishMetadataKey ||
			locked.PublishMetadataHash != current.PublishMetadataHash ||
			locked.PublishMetadataSize != current.PublishMetadataSize {
			return errRewriteRaceLost
		}
		// A migrate-on-read rewrite may only replace the generation the
		// reader authenticated. Unlike an explicit publish it cannot adopt an
		// out-of-band object merely because that object matches its output.
		oldIdentity, err := h.lockedPredecessor(ctx, predecessor, locked, predecessor.identity)
		if errors.Is(err, errPreImageMoved) || errors.Is(err, errPreImageDiverged) {
			return errRewriteRaceLost
		}
		if err != nil {
			return err
		}
		if err := installPredecessor(ctx, q, &locked, oldIdentity); err != nil {
			return err
		}
		storedIdentity, known, err := establishedRevisionIdentity(locked)
		if err != nil {
			return err
		}
		if !known {
			return errDivergentRevision
		}
		nextRevision, err := nextContentRevision(locked.ContentRevision, storedIdentity, identity)
		if err != nil {
			return err
		}
		_, err = q.CompareAndSwapTranscriptBlob(ctx, sqlc.CompareAndSwapTranscriptBlobParams{
			BlobKey: string(newDescriptor.ObjectKey()), WrappedDataKey: newDescriptor.WrappedDEK(), EncryptionAlgorithm: string(newDescriptor.Algorithm()), KeyVersion: int32(newDescriptor.KeyVersion()),
			ContentHash: pgtype.Text{String: string(identity.Hash()), Valid: true}, PlaintextSize: pgtype.Int8{Int64: identity.PlaintextSize(), Valid: true}, ID: row.ID,
			ExpectedBlobKey: string(oldDescriptor.ObjectKey()), ExpectedWrappedDataKey: oldDescriptor.WrappedDEK(), ExpectedEncryptionAlgorithm: string(oldDescriptor.Algorithm()), ExpectedKeyVersion: int32(oldDescriptor.KeyVersion()),
			ContentRevision: nextRevision, ExpectedContentRevision: locked.ContentRevision,
			ExpectedContentHash: locked.ContentHash, ExpectedBlobSizeBytes: locked.BlobSizeBytes,
			ExpectedSegmentedIdentityHash: locked.SegmentedIdentityHash, ExpectedSegmentedIdentitySize: locked.SegmentedIdentitySize,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errRewriteRaceLost
		}
		if err != nil {
			return err
		}
		if oldMetadata != nil {
			key, hash, size := metadataObjectParams(newMetadata)
			replaced, err := q.ReplaceTranscriptPublishMetadataObject(ctx, sqlc.ReplaceTranscriptPublishMetadataObjectParams{
				ID: row.ID, PublishMetadataKey: key, PublishMetadataHash: hash, PublishMetadataSize: size,
				ExpectedPublishMetadataKey: pgtype.Text{String: string(oldMetadata.Key()), Valid: true},
			})
			if err != nil {
				return fmt.Errorf("replace publish metadata object: %w", err)
			}
			if replaced != 1 {
				return fmt.Errorf("replace publish metadata object: the row no longer holds the metadata object the rewrite read")
			}
		}
		// A pending identity names no replaced hash, so there is nothing to
		// record; the lineage starts at the first known hash.
		if replaced, known := replacedIdentity.Known(); known {
			if err := q.RecordTranscriptContentRewrite(ctx, sqlc.RecordTranscriptContentRewriteParams{
				TranscriptID: row.ID, ReplacedContentHash: string(replaced.Hash()), InstalledContentHash: string(identity.Hash()), ReplacedWasLegacy: replacedShape == ShapeRawJSONL,
			}); err != nil {
				return fmt.Errorf("record content rewrite: %w", err)
			}
		}
		return nil
	})
	lost := errors.Is(result.Err, errRewriteRaceLost)
	if lost {
		result.Err = nil
	}
	installed := result.Err == nil && !lost
	decision := cleanupDecision("rewrite", result.Completion, installed)
	if decision.DeleteSuperseded {
		_, _ = h.deleteGenerationForCleanup(ctx, cleanupRewriteSuperseded, row.ID, oldDescriptor, oldMetadata, result.Completion)
	} else if decision.DeleteCandidate {
		_, _ = h.deleteGenerationForCleanup(ctx, cleanupRewriteCandidate, row.ID, newDescriptor, newMetadata, result.Completion)
	} else if decision.Reconcile {
		emitBlobReconciliation("rewrite", row.ID, newDescriptor, result.Completion)
		emitMetadataReconciliation("rewrite", row.ID, newMetadata, result.Completion)
		emitBlobReconciliation("rewrite", row.ID, oldDescriptor, result.Completion)
		emitMetadataReconciliation("rewrite", row.ID, oldMetadata, result.Completion)
	}
	if result.Err != nil {
		return nil, fmt.Errorf("canonical transcript rewrite failed because the encrypted database transaction did not install the migrated descriptor in handler.rewriteCanonicalTranscript after candidate upload; completion=%s determines candidate cleanup and no response was served; inspect transcript_blob_reconciliation_required when completion is ambiguous, restore PostgreSQL, then retry: %w", result.Completion, result.Err)
	}
	if lost {
		return nil, nil
	}
	h.purgeTranscriptContent(row.ID, purgeRewrite)
	return &identity, nil
}

func (h *Handler) UpdateTranscript(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	pgID := toPgUUID(id)
	transcript, err := h.queries.GetTranscriptByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}

	if transcript.OwnerID != user.PgID() {
		writeError(w, http.StatusForbidden, "Not the transcript owner")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Failed to read owner update request")
		return
	}
	// Preserve the browser's shipped empty-string spelling for an un-license
	// request while the successor contract uses explicit null for the same intent.
	var compatibilityFields map[string]json.RawMessage
	if json.Unmarshal(body, &compatibilityFields) == nil && string(compatibilityFields["license"]) == `""` {
		compatibilityFields["license"] = json.RawMessage("null")
		body, _ = json.Marshal(compatibilityFields)
	}
	req, err := schema.DecodeOwnerTranscriptUpdateRequest(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if req.Title != nil {
		if h.titles == nil {
			writeError(w, http.StatusUnprocessableEntity, "title update rejected because PATCH title validation is unavailable before the database write; no transcript row changed; restore the title safety service and retry")
			return
		}
		result, validationErr := h.titles.Sanitize(*req.Title, redact.TitleContext{Harness: schema.Harness(transcript.ModelProvider), ProjectPath: transcript.ProjectPath.String})
		if validationErr != nil {
			writeError(w, http.StatusUnprocessableEntity, "title update rejected because PATCH title validation failed before the database write; no transcript row changed; retry after the title safety service is restored")
			return
		}
		if result.HasSensitiveContent() {
			writeError(w, http.StatusUnprocessableEntity, titleValidationMessage(result.Categories))
			return
		}
	}

	// Build the partial-update intent; the writer resolves omitted fields against the
	// LOCKED pre-image inside the txn (so a concurrent edit is not reverted). License
	// is menu-constrained: omitted ⇒ preserve, "" ⇒ clear to NULL, a menu value ⇒ set.
	// PATCH validation is handler-owned because the publish contract does not apply.
	patch := metadataPatch{
		Title:       req.Title,
		Description: req.Description,
		Tags:        req.Tags,
	}
	if req.Visibility != nil {
		visibility := req.Visibility.String()
		patch.Visibility = &visibility
	}
	if req.License.IsSet() {
		patch.LicenseProvided = true
		if license, ok := req.License.Value(); ok {
			patch.License = pgtype.Text{String: string(license), Valid: true}
		} else {
			patch.License = pgtype.Text{Valid: false}
		}
	}

	// One txn, actor = the editor. The migration-026 UPDATE trigger writes
	// license_changed / visibility_changed / governance_changed iff a governance
	// axis actually moved (its WHEN clause is the no-op suppression).
	var updated sqlc.Transcript
	var tags []sqlc.Tag
	// The visibility this transaction replaces, read under the lock it takes.
	// The handler's own read above happened before the lock, so a second update
	// serialized between them could make it stale — and the refresh below
	// depends on knowing whether this change crossed anything.
	var lockedVisibility string
	err = h.withPublishLocks(r.Context(), user.PgID(), transcript.LocalID, nil, func(conn *pgxpool.Conn) error {
		return h.inTxAsOnConn(r.Context(), conn, user.PgID(), func(q Querier) error {
			pre, preErr := q.GetTranscriptGovernanceForUpdate(r.Context(), pgID)
			if preErr != nil {
				return preErr
			}
			lockedVisibility = pre.Visibility
			var txErr error
			updated, txErr = applyMetadataPatch(r.Context(), q, pgID, patch)
			if txErr != nil {
				return txErr
			}
			if patch.Tags != nil {
				if err := linkTagsWithQuerier(r.Context(), q, pgID, *patch.Tags); err != nil {
					return err
				}
			}
			tags, txErr = q.GetTranscriptTags(r.Context(), pgID)
			return txErr
		})
	})
	if errors.Is(err, errUnlicenseBlocked) {
		writeError(w, http.StatusBadRequest, errUnlicenseBlocked.Error())
		return
	}
	if errors.Is(err, errSharedVisibilityRequiresNarrowing) {
		writeError(w, http.StatusBadRequest, errSharedVisibilityRequiresNarrowing.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update transcript")
		return
	}

	// An attachment advertises the prompts behind a pull request, so an owner
	// who changes one of them has changed what that pull request claims — in
	// either direction: narrowing must withdraw the row, and widening it back
	// must put the row where it was. The repost happens here, where the owner's
	// own change is known, rather than waiting for some later GitHub event to
	// notice.
	//
	// It must not fail the update the owner asked for: a GitHub failure is
	// logged and the next refresh retries, which is the publish hook's
	// discipline too.
	if patch.Visibility != nil && updated.Visibility != lockedVisibility {
		// The change committed; going public enters the checked set.
		h.nudgeIntegrity()
		h.purgeTranscriptContent(pgID, purgeVisibility)
		if refreshErr := h.refreshAttachmentsForTranscriptVisibility(r.Context(), pgID); refreshErr != nil {
			log.Printf("pull request attachment refresh after a visibility change failed: %v", refreshErr)
		}
	}

	// Note: Tags are not part of schema.PublishRequest in the new wire format

	transcriptID, err := schema.NewTranscriptID(id.String())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to construct owner update response")
		return
	}
	tagNames := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagNames = append(tagNames, tag.Name)
	}
	frontendURL := "https://localhost"
	if h.cfg != nil && h.cfg.FrontendURL != "" {
		frontendURL = h.cfg.FrontendURL
	}
	response := schema.OwnerTranscriptUpdateResponse{TranscriptID: transcriptID, TranscriptURL: transcriptFrontendURL(frontendURL, transcriptID), Title: pgTextPointer(updated.Title), Description: pgTextPointer(updated.Description), Tags: tagNames, License: pgLicense(updated.LicenseID), Visibility: schema.TranscriptUpdateVisibility(updated.Visibility), UpdatedAt: updated.UpdatedAt.Time.UnixMilli()}
	if err := response.Validate(); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to validate owner update response against the pinned schema; the stored transcript was updated but its response cannot be represented, so inspect the transcript visibility before retrying")
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) DeleteTranscript(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	pgID := toPgUUID(id)
	transcript, err := h.queries.GetTranscriptByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}

	if transcript.OwnerID != user.PgID() {
		writeError(w, http.StatusForbidden, "Not the transcript owner")
		return
	}

	if h.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "Encrypted transcript deletion is unavailable because the blob store was not composed in handler.DeleteTranscript before row removal; no database state changed; configure key custody and object storage, then restart and retry")
		return
	}
	var affected []sqlc.PullRequestAttachment
	var rowDeleted bool
	var deleteSucceeded bool
	err = h.withPublishLocks(r.Context(), user.PgID(), transcript.LocalID, nil, func(conn *pgxpool.Conn) error {
		queries := h.queries
		if conn != nil {
			queries = sqlc.New(conn)
		}
		current, err := queries.GetTranscriptByID(r.Context(), pgID)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Transcript not found")
			return nil
		}
		if err != nil {
			// A database failure is not proof the transcript is gone. Nothing
			// was changed, so the owner can retry.
			slog.Error("transcript deletion could not re-read the row under its lock",
				"operation", "delete", "stage", "locked_reread", "transcript_id", id,
				"consequence", "nothing was deleted", "remediation", "retry after PostgreSQL recovers", "error", err)
			writeError(w, http.StatusInternalServerError, "Failed to delete transcript")
			return nil
		}
		if current.OwnerID != user.PgID() {
			writeError(w, http.StatusForbidden, "Not the transcript owner")
			return nil
		}

		// The locked read supplies reconciliation evidence when the outcome
		// cannot be proved. A known commit deletes the descriptors returned by
		// the DELETE, never a stale pre-lock read.
		readDescriptor, err := descriptorFromTranscript(current)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return nil
		}
		readMetadata, err := metadataObjectFromTranscript(current)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return nil
		}
		var deleted sqlc.DeleteTranscriptReturningDescriptorRow
		result := h.inEncryptedTxAsOnConn(r.Context(), conn, user.PgID(), func(q Querier) error {
			// An account cascade does not take the publish lock. Hold the row
			// while collecting dependent state and deleting it, or observe that
			// the account deletion won before making any changes.
			locked, lockErr := q.GetTranscriptByIDForUpdate(r.Context(), pgID)
			if errors.Is(lockErr, pgx.ErrNoRows) {
				return errGenerationGone
			}
			if lockErr != nil {
				return lockErr
			}
			if locked.OwnerID != user.PgID() {
				return errGenerationGone
			}
			var err error
			affected, err = q.ListAttachmentsContainingTranscript(r.Context(), sqlc.ListAttachmentsContainingTranscriptParams{OwnerID: user.PgID(), TranscriptID: id.String()})
			if err != nil {
				return err
			}
			for _, attachment := range affected {
				if len(attachment.Digest) == 0 {
					continue
				}
				var stored schema.PromptDigest
				if err := json.Unmarshal(attachment.Digest, &stored); err != nil {
					return err
				}
				pruned, err := digest.Restrict(stored, func(itemID schema.TranscriptID) bool { return string(itemID) != id.String() })
				if err != nil {
					return err
				}
				encoded, err := encodeDigest(pruned)
				if err != nil {
					return err
				}
				if err := q.SetPullRequestAttachmentArtifacts(r.Context(), sqlc.SetPullRequestAttachmentArtifactsParams{ID: attachment.ID, HeadSha: attachment.HeadSha, CommentID: attachment.CommentID, CheckRunID: attachment.CheckRunID, Digest: encoded}); err != nil {
					return err
				}
			}
			// An open flag outlives the row as a content-free record, so a later
			// publish of the same session starts out flagged.
			if err := q.RecordIntegrityTombstone(r.Context(), pgID); err != nil {
				return err
			}
			var deleteErr error
			deleted, deleteErr = q.DeleteTranscriptReturningDescriptor(r.Context(), pgID)
			return deleteErr
		})
		decision := cleanupDecision("delete", result.Completion, result.Err == nil)
		if !decision.DeleteTarget {
			if decision.Reconcile {
				emitBlobReconciliation("delete", current.ID, readDescriptor, result.Completion)
				emitMetadataReconciliation("delete", current.ID, readMetadata, result.Completion)
			}
			if errors.Is(result.Err, errGenerationGone) {
				writeError(w, http.StatusNotFound, "Transcript not found")
				return nil
			}
			writeError(w, http.StatusInternalServerError, "Failed to delete transcript")
			return nil
		}
		rowDeleted = true
		// The row transaction has committed. Keep the advisory lock through
		// cleanup so another writer cannot recreate an object during deletion.
		deletedDescriptor, descriptorErr := descriptorFromColumns(deleted.BlobKey, deleted.WrappedDataKey, deleted.EncryptionAlgorithm, deleted.KeyVersion)
		deletedMetadata, metadataErr := metadataObjectFromColumns(deleted.PublishMetadataKey, deleted.PublishMetadataHash, deleted.PublishMetadataSize)
		if mapErr := errors.Join(descriptorErr, metadataErr); mapErr != nil {
			emitBlobReconciliation(string(cleanupDeleteTarget), current.ID, readDescriptor, result.Completion)
			emitMetadataReconciliation(string(cleanupDeleteTarget), current.ID, readMetadata, result.Completion)
			writeError(w, http.StatusInternalServerError, mapErr.Error())
			return nil
		}
		if _, err := h.deleteGenerationForCleanup(r.Context(), cleanupDeleteTarget, current.ID, deletedDescriptor, deletedMetadata, result.Completion); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return nil
		}
		deleteSucceeded = true
		return nil
	})
	if rowDeleted {
		h.purgeTranscriptContent(pgID, purgeDelete)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to serialize transcript deletion; restore PostgreSQL access and retry")
		return
	}
	// Bindings have cascaded away; refresh the captured attachments after the
	// publish lock is released so the refresh may acquire its own locks. The
	// row is already gone even if post-commit object cleanup failed.
	if rowDeleted && h.gh != nil && len(affected) > 0 {
		ctx, cancel := attachmentWorkContext(r.Context())
		defer cancel()
		if err := h.refreshKnownAttachments(ctx, affected); err != nil {
			log.Printf("pull request attachment refresh after transcript deletion failed: %v", err)
		}
	}
	if !deleteSucceeded {
		return
	}
	writeJSON(w, http.StatusOK, schema.VillageStatusResponse{Status: "deleted"})
}

func (h *Handler) ShareTranscript(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}
	transcript, err := h.queries.GetTranscriptByID(r.Context(), toPgUUID(id))
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}
	if transcript.OwnerID != user.PgID() {
		writeError(w, http.StatusForbidden, "Not the transcript owner")
		return
	}
	// Read and validate the body before taking the publish lock, so a
	// malformed request never holds the lock.
	body, ok := h.readContractBody(w, r, opShareTranscript)
	if !ok {
		return
	}
	var widened bool
	if err := h.withPublishLocks(r.Context(), user.PgID(), transcript.LocalID, nil, func(conn *pgxpool.Conn) error {
		widened = h.shareTranscriptLocked(w, r, conn, body.Declared)
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to serialize transcript sharing; retry the share operation")
		return
	}
	// Moving a private transcript to shared changes what a pull request that
	// binds it may advertise, exactly as an owner's own visibility change does.
	// The repost runs after the publish locks are released, because it may take
	// them itself, and it never fails the share.
	if widened {
		h.purgeTranscriptContent(transcript.ID, purgeVisibility)
		if refreshErr := h.refreshAttachmentsForTranscriptVisibility(r.Context(), transcript.ID); refreshErr != nil {
			log.Printf("pull request attachment refresh after a share widened a transcript failed: %v", refreshErr)
		}
	}
}

// shareTranscriptLocked writes the share response and reports whether it moved
// the transcript from private to shared.
func (h *Handler) shareTranscriptLocked(w http.ResponseWriter, r *http.Request, conn *pgxpool.Conn, declared []byte) bool {
	user := GetUser(r.Context())
	q := h.queries
	if conn != nil {
		q = sqlc.New(conn)
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return false
	}

	pgID := toPgUUID(id)
	transcript, err := q.GetTranscriptByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return false
	}
	if transcript.OwnerID != user.PgID() {
		writeError(w, http.StatusForbidden, "Not the transcript owner")
		return false
	}

	var req struct {
		GroupIDs []string `json:"group_ids"`
	}
	if err := json.Unmarshal(declared, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return false
	}

	// Parse and deduplicate the entire requested set before opening the write
	// transaction. An invalid or refused target never becomes a skipped success.
	groups := make([]pgtype.UUID, 0, len(req.GroupIDs))
	seen := map[pgtype.UUID]bool{}
	for _, gidStr := range req.GroupIDs {
		gid, err := uuid.Parse(gidStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "The share names an invalid collective ID. Nothing was submitted; select valid collectives and explicitly retry.")
			return false
		}
		pgGID := toPgUUID(gid)
		if !seen[pgGID] {
			seen[pgGID] = true
			groups = append(groups, pgGID)
		}
	}
	if len(groups) == 0 {
		writeError(w, http.StatusBadRequest, "No collective was selected. Nothing was submitted and visibility is unchanged; select at least one collective and explicitly retry.")
		return false
	}
	widened := false
	var shares []sqlc.ListTranscriptSharesRow
	err = h.inCollectiveAuthorityTx(r.Context(), conn, user.PgID(), groups, func(ctx context.Context, q Querier) error {
		r = r.WithContext(ctx)
		current, err := q.GetTranscriptByID(r.Context(), pgID)
		if err != nil {
			return err
		}
		if current.OwnerID != user.PgID() {
			return &shareOperationRefusal{http.StatusForbidden, "Not the transcript owner; nothing was submitted. Reload your own transcripts before retrying."}
		}
		statuses := make(map[pgtype.UUID]ShareStatus, len(groups))
		live := make(map[pgtype.UUID]bool, len(groups))
		for _, groupID := range groups {
			status, err := finalShareStatus(r.Context(), q, user, groupID)
			if err != nil {
				return err
			}
			statuses[groupID] = status
			latest, err := q.GetLatestShareAttempt(r.Context(), sqlc.GetLatestShareAttemptParams{TranscriptID: pgID, GroupID: groupID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			live[groupID] = err == nil && shareAttemptIsLive(latest.Status)
		}
		newAttempts := 0
		for _, groupID := range groups {
			if live[groupID] {
				continue
			}
			if err := q.ShareTranscriptWithStatus(r.Context(), sqlc.ShareTranscriptWithStatusParams{TranscriptID: pgID, GroupID: groupID, Status: string(statuses[groupID])}); err != nil {
				if kind := classifyShareAttemptConflict(err); kind != shareAttemptConflictNone {
					message := " already has a submission awaiting review; withdraw it or wait for its decision before submitting again."
					if kind == shareAttemptConflictEventNum {
						message = " lost the race for its place in collective history; explicitly share it again to read the current submission state."
					}
					return &shareOperationRefusal{http.StatusConflict, "Transcript " + id.String() + " in collective " + uuid.UUID(groupID.Bytes).String() + message + " Nothing from this share operation was committed."}
				}
				return err
			}
			newAttempts++
		}
		if newAttempts == 0 && current.Visibility != dbVisibilityPrivate {
			return &shareOperationRefusal{http.StatusConflict, "This transcript is already submitted to " + pluralCollectives(len(groups)) + ". Nothing was changed. Withdraw or wait for the existing submission to be decided before submitting again."}
		}
		if current.Visibility == dbVisibilityPrivate {
			shared := dbVisibilityShared
			if _, err := applyMetadataPatch(r.Context(), q, pgID, metadataPatch{Visibility: &shared}); err != nil {
				return err
			}
			widened = true
		}
		shares, err = q.ListTranscriptShares(r.Context(), pgID)
		return err
	})
	if err != nil {
		var refusal *shareOperationRefusal
		if errors.As(err, &refusal) {
			writeError(w, refusal.status, refusal.message)
		} else {
			writeError(w, http.StatusInternalServerError, "The database could not confirm this share operation. Reload current submissions and visibility before explicitly retrying; an earlier content upload is a separate operation and is not rolled back.")
		}
		return false
	}
	// The share committed, so the transcript may have entered the checked set.
	h.nudgeIntegrity()
	writeJSON(w, http.StatusOK, shares)
	return widened
}

func (h *Handler) UnshareTranscript(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}
	groupID, err := uuid.Parse(chi.URLParam(r, "groupID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	pgID := toPgUUID(id)
	transcript, err := h.queries.GetTranscriptByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}
	if transcript.OwnerID != user.PgID() {
		writeError(w, http.StatusForbidden, "Not the transcript owner")
		return
	}

	// The withdrawal and the visibility it implies are one transaction, under
	// the same publish lock every other writer of this transcript's audience
	// holds, so a concurrent share or republish cannot interleave between them.
	var narrowed bool
	err = h.withPublishLocks(r.Context(), user.PgID(), transcript.LocalID, nil, func(conn *pgxpool.Conn) error {
		return h.inTxAsOnConn(r.Context(), conn, user.PgID(), func(q Querier) error {
			var txErr error
			narrowed, txErr = unshareAndNarrow(r.Context(), q, pgID, toPgUUID(groupID))
			return txErr
		})
	})
	if err != nil {
		slog.Error("transcript_unshare_failed",
			"transcript_id", id.String(),
			"group_id", groupID.String(),
			"meaning", "the owner's withdrawal and any narrowing it implied were rolled back",
			"error", err)
		writeError(w, http.StatusInternalServerError, "Could not withdraw this transcript from collective "+groupID.String()+
			" because the withdrawal could not be recorded. Retry the unshare: repeating it is safe, because it withdraws only a submission that is still live.")
		return
	}

	h.purgeTranscriptContent(pgID, purgeUnshare)

	// A pull request's check says whether anyone besides the author can read
	// what is attached, so the narrowing is what changes what the pull request
	// may claim. The repost runs after the publish locks are released, because
	// it may take them itself, and it never fails the unshare the owner asked
	// for.
	if narrowed {
		if refreshErr := h.refreshAttachmentsForTranscriptVisibility(r.Context(), pgID); refreshErr != nil {
			log.Printf("pull request attachment refresh after an unshare failed: %v", refreshErr)
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "unshared"})
}

// unshareAndNarrow withdraws the owner's live submission of a transcript to one
// collective and, when that leaves no collective holding a live submission,
// narrows a shared transcript to private: 'shared' with nobody to share with
// describes an audience that no longer exists, while private says what is true
// and is exactly what the next share flips from. A public transcript stays
// public. It runs inside inTxAs, so the narrowing is attributed to the owner by
// the migration-026 trigger. It reports whether it narrowed.
//
// Withdrawing a pair with nothing live withdraws nothing (withdrawLiveShare),
// so a repeated unshare (a double click, or a retry after a lost answer) is a
// 200; the narrowing rule still applies to it.
func unshareAndNarrow(ctx context.Context, q Querier, transcriptID, groupID pgtype.UUID) (bool, error) {
	if _, err := withdrawLiveShare(ctx, q, transcriptID, groupID); err != nil {
		return false, err
	}
	live, err := q.TranscriptHasLiveShareAttempt(ctx, transcriptID)
	if err != nil {
		return false, fmt.Errorf("read the transcript's remaining submissions: %w", err)
	}
	if live {
		return false, nil
	}
	pre, err := q.GetTranscriptGovernanceForUpdate(ctx, transcriptID)
	if err != nil {
		return false, fmt.Errorf("lock the transcript before narrowing it: %w", err)
	}
	if pre.Visibility != dbVisibilityShared {
		return false, nil
	}
	private := dbVisibilityPrivate
	if _, err := applyMetadataPatch(ctx, q, transcriptID, metadataPatch{Visibility: &private}); err != nil {
		return false, fmt.Errorf("narrow the transcript once nothing is shared: %w", err)
	}
	return true, nil
}

// transcriptListPage is the parsed offset-page intent of GET /api/v1/transcripts:
// the one-based page, the closed page-size member, and the row offset they
// imply. `next_items` and `total` come from the same read, so the page number is
// the only client-supplied paging state.
type transcriptListPage struct {
	page    int
	perPage schema.PageSize
	offset  int
}

// pageSizeMenu renders the closed set from schema.AllPageSizes, so the handler
// never restates 25, 50, or 100 or drifts when the contract widens.
func pageSizeMenu() string {
	members := make([]string, len(schema.AllPageSizes))
	for i, size := range schema.AllPageSizes {
		members[i] = size.String()
	}
	return strings.Join(members, ", ")
}

// transcriptListResponse is the wire envelope of GET /api/v1/transcripts. Its
// six fields are the contract's schema.VillageTranscriptListResponse fields, in
// the contract's order; the rows keep the handler's existing public projections
// (transcript, tags, owner, owner_orgs, shares, attestations, pull_requests) and
// are asserted against the contract's row type by the response-shape test. The
// envelope is typed rather than a map so a renamed or dropped top-level field
// cannot compile.
type transcriptListResponse struct {
	Transcripts []map[string]any `json:"transcripts"`
	NextItems   []map[string]any `json:"next_items"`
	Total       int              `json:"total"`
	AgentTotal  int              `json:"agent_total"`
	Page        int              `json:"page"`
	PerPage     int              `json:"per_page"`
}

// parseTranscriptListPage reads the page and per_page a list request carries.
// An omitted page is page one. An omitted per_page is the contract's 25-row
// default; any other value must be a schema.PageSize member, and an out-of-set
// value is refused rather than quietly answered at a different size. The
// refusal happens before either read, so a hand-built URL fails closed.
func parseTranscriptListPage(q url.Values) (transcriptListPage, error) {
	page := 1
	if raw := strings.TrimSpace(q.Get("page")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err == nil && parsed > 0 {
			page = parsed
		}
	}
	perPage := schema.PageSize25
	if raw := strings.TrimSpace(q.Get("per_page")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			return transcriptListPage{}, fmt.Errorf(
				"per_page %q is not a whole number: GET /api/v1/transcripts accepts only the closed page sizes %s, so no transcript page was returned; omit per_page for the %s-row default or request one of the listed sizes",
				raw, pageSizeMenu(), schema.PageSize25.String(),
			)
		}
		size, err := schema.NewPageSize(parsed)
		if err != nil {
			return transcriptListPage{}, fmt.Errorf(
				"per_page %d is outside the closed page-size set: GET /api/v1/transcripts accepts only %s, so no transcript page was returned; omit per_page for the %s-row default or request one of the listed sizes",
				parsed, pageSizeMenu(), schema.PageSize25.String(),
			)
		}
		perPage = size
	}
	return transcriptListPage{page: page, perPage: perPage, offset: (page - 1) * int(perPage)}, nil
}

func (h *Handler) ListTranscripts(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "grouped" {
		h.listGroupedTranscripts(w, r)
		return
	}
	user := GetUser(r.Context())
	q := r.URL.Query()

	paging, err := parseTranscriptListPage(q)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	page, perPage, offset := paging.page, paging.perPage, paging.offset

	baseFrom := `FROM transcripts t
		LEFT JOIN transcript_tags tt ON t.id = tt.transcript_id
		LEFT JOIN tags tg ON tt.tag_id = tg.id`

	conditions := []string{}
	args := []any{}
	argIdx := 1

	if user != nil {
		viewer := fmt.Sprintf("$%d", argIdx)
		conditions = append(conditions,
			`(t.visibility = 'public' OR t.owner_id = `+viewer+` OR `+sharedReadSQL("t", viewer)+`)`)
		args = append(args, user.PgID())
		argIdx++
	} else {
		conditions = append(conditions, `t.visibility = 'public'`)
	}

	if search := q.Get("q"); search != "" {
		conditions = append(conditions, fmt.Sprintf(
			`(t.title ILIKE $%d OR t.description ILIKE $%d)`, argIdx, argIdx,
		))
		args = append(args, "%"+search+"%")
		argIdx++
	}

	if provider := q.Get("provider"); provider != "" {
		conditions = append(conditions, fmt.Sprintf(`t.model_provider = $%d`, argIdx))
		args = append(args, provider)
		argIdx++
	}

	// The owner, org, project and repo filters match only owners this viewer
	// may see as a profile, so a filter cannot tie anonymous rows to a person,
	// an organization, or a repository.
	filters := listFilterRequest{OwnerName: q.Get("owner"), Org: q.Get("org")}
	if project := q.Get("project"); project != "" {
		filters.Project = "%" + project + "%"
	}
	if repo := q.Get("repo"); repo != "" {
		filters.Repository = "%" + repo + "%"
	}
	ownerFilter, err := h.resolveOwnerFilter(r.Context(), user, filters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the owner or organization filter could not be resolved, so no transcript page was returned; retry the request")
		return
	}
	if ownerFilter.Active {
		conditions = append(conditions, fmt.Sprintf(`t.owner_id = ANY($%d::uuid[])`, argIdx))
		args = append(args, ownerFilter.OwnerIDs)
		argIdx++
	}

	if project := q.Get("project"); project != "" {
		conditions = append(conditions, fmt.Sprintf(`t.project_name ILIKE $%d`, argIdx))
		args = append(args, "%"+project+"%")
		argIdx++
	}

	if repo := q.Get("repo"); repo != "" {
		conditions = append(conditions, fmt.Sprintf(`t.git_remote ILIKE $%d`, argIdx))
		args = append(args, "%"+repo+"%")
		argIdx++
	}

	if tagsParam := q.Get("tags"); tagsParam != "" {
		tagNames := strings.Split(tagsParam, ",")
		placeholders := make([]string, len(tagNames))
		for i, name := range tagNames {
			placeholders[i] = fmt.Sprintf("$%d", argIdx)
			args = append(args, strings.TrimSpace(name))
			argIdx++
		}
		conditions = append(conditions, fmt.Sprintf(`tg.name IN (%s)`, strings.Join(placeholders, ",")))
	}

	// Everything above narrows WHO may see WHAT and WHICH sessions match the
	// caller's filters. The origin scope below is a separate axis layered on top,
	// and the agent tally must answer "how many agent sessions do these same
	// filters match", so the shared filter clause and its arguments are frozen
	// here before either scope appends to them.
	filterConditions := conditions
	filterArgs := args
	filterArgIdx := argIdx

	// Discovery scope, not access control. Absent, the listing hides
	// agent-driven sessions so they do not occupy a publisher's root-level list;
	// 'unknown' and 'user' rows are both listed normally, so a session Village
	// could not classify is never hidden. An explicit origin returns exactly
	// that one class, which is how the collapsed group fetches its rows. Either
	// way GET /api/v1/transcripts/{id} still resolves every transcript.
	requestedOrigin, originScoped, err := parseListOriginScope(q.Get("origin"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if originScoped {
		conditions = append(conditions, fmt.Sprintf(`t.session_origin = $%d`, argIdx))
		args = append(args, requestedOrigin.String())
		argIdx++
	} else {
		conditions = append(conditions, fmt.Sprintf(`t.session_origin <> $%d`, argIdx))
		args = append(args, sessionorigin.Agent.String())
		argIdx++
	}

	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}

	agentConditions := append(append([]string{}, filterConditions...), fmt.Sprintf(`t.session_origin = $%d`, filterArgIdx))
	agentCountArgs := append(append([]any{}, filterArgs...), sessionorigin.Agent.String())
	agentCountQuery := "SELECT count(DISTINCT t.id) " + baseFrom +
		" WHERE " + strings.Join(agentConditions, " AND ")

	orderBy := discoveryOrderClause(q.Get("sort"))

	countQuery := "SELECT count(DISTINCT t.id) " + baseFrom + where

	// Name-addressed scanning (db tags + RowToStructByName): the SELECT and the
	// struct can't drift apart, so a migration's new column can never again
	// silently serialize as null on this surface (the license_id regression), and
	// a scan error is a loud 500 instead of a silently dropped row.
	//
	// The DISTINCT rows are ordered outside the subquery, under the same alias t:
	// PostgreSQL lets SELECT DISTINCT order only by expressions in its select
	// list, and the token total is an expression over selected columns.
	selectQuery := "SELECT * FROM (SELECT DISTINCT " + transcriptSelectColumns + " " +
		baseFrom + where + ") AS t" + orderBy + fmt.Sprintf(" LIMIT $%d OFFSET $%d", argIdx, argIdx+1)

	// The counts and the page read describe one database snapshot: they run in a
	// single read-only REPEATABLE READ transaction, so a publish or delete
	// committed after the snapshot is taken can never make `total` or
	// `agent_total` disagree with the rows on the returned page. selectArgs is
	// built without aliasing the shared args backing array so the count reads are
	// unaffected by the appended LIMIT/OFFSET.
	// The page read carries the requested page plus up to one more page, so
	// `next_items` can state the following page's group keys without a second
	// read. The bound is 2*perPage, so a full second page still proves another
	// page follows it.
	scanLimit := 2 * int(perPage)
	selectArgs := append(append([]any{}, args...), scanLimit, offset)
	snapshot, err := h.listDiscoverySnapshot(r.Context(), discoverySnapshotRequest{
		countQuery:      countQuery,
		countArgs:       args,
		agentCountQuery: agentCountQuery,
		agentCountArgs:  agentCountArgs,
		selectQuery:     selectQuery,
		selectArgs:      selectArgs,
	})
	total, listed := snapshot.total, snapshot.rows
	if err != nil {
		// Preserve the stage-tagged snapshot error (open / count / page / scan /
		// commit) for operators before the caller receives the generic 500. The
		// wrapped error carries only the failing stage and the database error, not
		// the request's filter values, transcript content, or identity data, so
		// this stays inside the no-sensitive-logging boundary. Mirrors the
		// structured-field shape used by rollbackTxBestEffort in tx.go.
		slog.Error("discovery listing failed",
			"operation", "list_transcripts",
			"stage", "read_only_discovery_snapshot",
			"consequence", "no transcript page was returned to the caller",
			"remediation", "retry the request; if it persists verify PostgreSQL availability and connection-pool health",
			"error", err)
		writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the read-only discovery snapshot could not be completed, so no transcript page was returned; retry the request, and if it persists verify PostgreSQL availability")
		return
	}

	// Every per-row field below is read for the whole page at once, so a page
	// of fifty rows costs the same number of queries as a page of one.
	var transcriptIDs []pgtype.UUID
	ownerIDSet := map[pgtype.UUID]bool{}
	var ownerIDs []pgtype.UUID
	for _, t := range listed {
		transcriptIDs = append(transcriptIDs, t.ID)
		if !ownerIDSet[t.OwnerID] {
			ownerIDSet[t.OwnerID] = true
			ownerIDs = append(ownerIDs, t.OwnerID)
		}
	}

	// Batch tags by transcript. A transcript with none serialises as [], as the
	// per-row read it replaces did. A failed read fails the page: one failure
	// would otherwise blank the tags and owner of every row on it.
	tagsByTranscript := map[pgtype.UUID][]sqlc.Tag{}
	if len(transcriptIDs) > 0 {
		allTags, err := h.queries.ListTagsByTranscriptIDs(r.Context(), transcriptIDs)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the tags of the listed transcripts could not be read, so no transcript page was returned; retry the request")
			return
		}
		for _, tag := range allTags {
			tagsByTranscript[tag.TranscriptID] = append(tagsByTranscript[tag.TranscriptID], sqlc.Tag{ID: tag.ID, Name: tag.Name})
		}
	}

	// Every owner on the page as this viewer may see them, in one read.
	ownersByID, err := h.resolvePublicOwners(r.Context(), user, ownerIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the owners of the listed transcripts could not be read, so no transcript page was returned; retry the request")
		return
	}

	type parsedTranscript struct {
		t     sqlc.Transcript
		tags  []sqlc.Tag
		owner schema.VillagePublicOwner
	}
	var parsed []parsedTranscript
	for _, t := range listed {
		tags := tagsByTranscript[t.ID]
		if tags == nil {
			tags = []sqlc.Tag{}
		}
		parsed = append(parsed, parsedTranscript{t: t, tags: tags, owner: ownersByID.of(t.OwnerID)})
	}

	// The pull requests each row is attached to, as the caller may read them. A
	// summary that could not be read is refused rather than served as none.
	pullRequests, err := h.pullRequestSummaries(r.Context(), user, transcriptIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the pull requests of the listed transcripts could not be read, so no transcript page was returned; retry the request")
		return
	}

	// Batch org badges by owner. Only owners shown as a profile carry them: an
	// organization login can identify a person, and the row names no account.
	orgsByOwner := map[pgtype.UUID][]listOwnerOrganization{}
	shownOwners := make([]pgtype.UUID, 0, len(ownerIDs))
	for _, id := range ownerIDs {
		if ownersByID.of(id).IsProfile() {
			shownOwners = append(shownOwners, id)
		}
	}
	if len(shownOwners) > 0 {
		allOrgs, _ := h.queries.ListVisibleOrgsByUserIDs(r.Context(), shownOwners)
		for _, o := range allOrgs {
			orgsByOwner[o.UserID] = append(orgsByOwner[o.UserID], listOwnerOrganization{OrgLogin: o.OrgLogin, AvatarURL: o.AvatarUrl})
		}
	}

	// Batch shares by transcript. A viewer who does not own a row is told only
	// the accepted associations the detail route would disclose to them
	// (ListTranscriptsCollectivesForViewer): collective visibility and the
	// owner's discoverability both apply. The owner keeps every association.
	sharesByTranscript := map[pgtype.UUID][]sqlc.ListSharesByTranscriptIDsRow{}
	if len(transcriptIDs) > 0 {
		allShares, _ := h.queries.ListSharesByTranscriptIDs(r.Context(), transcriptIDs)
		ownedByViewer := map[pgtype.UUID]bool{}
		foreign := []pgtype.UUID{}
		for _, t := range listed {
			if user != nil && t.OwnerID == user.PgID() {
				ownedByViewer[t.ID] = true
			} else {
				foreign = append(foreign, t.ID)
			}
		}
		disclosed := map[[2]pgtype.UUID]bool{}
		if len(foreign) > 0 {
			visible, err := h.queries.ListTranscriptsCollectivesForViewer(r.Context(), sqlc.ListTranscriptsCollectivesForViewerParams{
				TranscriptIds: foreign, ViewerID: viewerID(user),
			})
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the disclosed collectives of the listed transcripts could not be read, so no transcript page was returned; retry the request")
				return
			}
			for _, row := range visible {
				disclosed[[2]pgtype.UUID{row.TranscriptID, row.GroupID}] = true
			}
		}
		for _, s := range allShares {
			if !ownedByViewer[s.TranscriptID] && !disclosed[[2]pgtype.UUID{s.TranscriptID, s.GroupID}] {
				continue
			}
			sharesByTranscript[s.TranscriptID] = append(sharesByTranscript[s.TranscriptID], s)
		}
	}

	// Batch the project identities for the page: one statement for every
	// (owner, project) pair on it, never one per row.
	identityKeys := make([]projectIdentityKey, 0, len(parsed))
	for _, p := range parsed {
		identityKeys = append(identityKeys, projectIdentityKey{OwnerID: p.t.OwnerID, ProjectHash: p.t.ProjectHash})
	}
	resolvedProjects := h.resolveProjectIdentities(r.Context(), identityKeys)

	// Batch attestations by transcript. An attestation names an organization
	// its attester belongs to, so the organization of an attester who is
	// anonymous to the viewer is withheld (the row names no attester).
	attestsByTranscript := map[pgtype.UUID][]listAttestation{}
	if len(transcriptIDs) > 0 {
		allAttests, _ := h.queries.ListAttestationsByTranscriptIDs(r.Context(), transcriptIDs)
		attesterIDs := make([]pgtype.UUID, 0, len(allAttests))
		for _, a := range allAttests {
			attesterIDs = append(attesterIDs, a.AttesterID)
		}
		attesters, err := h.resolvePublicOwners(r.Context(), user, attesterIDs)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the attesters of the listed transcripts could not be resolved, so no transcript page was returned; retry the request")
			return
		}
		for _, a := range allAttests {
			orgLogin := a.OrgLogin
			if !attesters.of(a.AttesterID).IsProfile() {
				orgLogin = ""
			}
			attestsByTranscript[a.TranscriptID] = append(attestsByTranscript[a.TranscriptID], listAttestation{
				TranscriptID: a.TranscriptID, OrgLogin: orgLogin, AttestationType: a.AttestationType, CreatedAt: a.CreatedAt,
			})
		}
	}

	parents, err := h.resolveParentTranscriptsOf(r.Context(), user, listed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list transcripts: the parent sessions of the listed transcripts could not be resolved, so no transcript page was returned; retry the request")
		return
	}

	// The read carries the requested page and then up to one more page. The
	// first `perPage` rows are the page; the rest are `next_items`, so a host
	// can pre-compute the group keys of the following page without a second
	// request. A full second page is fine: only an empty next_items means the
	// traversal is done. An out-of-range page reads no rows, so both arrays are
	// empty and the client clamps from the echoed total.
	pageRows := len(parsed)
	if pageRows > int(perPage) {
		pageRows = int(perPage)
	}
	rowJSON := func(p parsedTranscript) map[string]any {
		return map[string]any{
			"transcript":    listTranscriptResponse(p.t, resolvedProjects[projectIdentityKey{OwnerID: p.t.OwnerID, ProjectHash: p.t.ProjectHash}]).withParent(parents.of(p.t.ID)).withholdRepository(p.owner),
			"tags":          p.tags,
			"owner":         p.owner,
			"owner_orgs":    listOwnerOrganizations(orgsByOwner[p.t.OwnerID]),
			"shares":        sharesByTranscript[p.t.ID],
			"attestations":  attestsByTranscript[p.t.ID],
			"pull_requests": pullRequests[p.t.ID],
		}
	}
	transcripts := make([]map[string]any, 0, pageRows)
	for _, p := range parsed[:pageRows] {
		transcripts = append(transcripts, rowJSON(p))
	}
	nextItems := make([]map[string]any, 0, len(parsed)-pageRows)
	for _, p := range parsed[pageRows:] {
		nextItems = append(nextItems, rowJSON(p))
	}

	writeJSON(w, http.StatusOK, transcriptListResponse{
		Transcripts: transcripts,
		// The following page's rows, for the table's group-continuation keys.
		// Empty when the requested page is the last one reachable.
		NextItems: nextItems,
		Total:     int(total),
		// How many agent-driven sessions the SAME filters match, so a client can
		// render the collapsed "+ N agent sessions" group without guessing or
		// issuing a second speculative request.
		AgentTotal: int(snapshot.agentTotal),
		Page:       page,
		// The closed page size the page was read at, echoed so the client can
		// divide `total` into real page numbers. The server never clamps a page:
		// it echoes the requested page and returns an empty list when it is out
		// of range, and the client requests the last page in a second step.
		PerPage: int(perPage),
	})
}

// discoveryTokenTotalSQL is a transcript's token total, from columns every row
// already stores: the legacy token_count when present, else tokens_in plus
// tokens_out, a missing side counting as zero, and NULL when all three are
// absent so the row sorts last. A publish stores the split and leaves
// token_count NULL, so ordering by token_count alone left every current row
// unordered. The frontend's transcriptTokens (frontend/src/lib/format.ts) shows
// the same total; the two change together. The sum is numeric because two
// BIGINT columns can add past the BIGINT range.
const discoveryTokenTotalSQL = "COALESCE(t.token_count::numeric, t.tokens_in::numeric + t.tokens_out::numeric, t.tokens_in::numeric, t.tokens_out::numeric)"

// discoveryOrderClause returns the ORDER BY clause for the GET /api/v1/transcripts
// discovery listing. Each sort mode keeps its user-selected primary column but
// ends with two deterministic tie-breakers: published_at DESC then the primary
// key t.id DESC. Because t.id is unique and NOT NULL it is a total order, so rows
// that tie on the primary sort column (equal published_at, displayed_turn_count,
// token_count, or duration_ms) always take the same position across repeated
// reads and adjacent offset pages — offset pagination can no longer duplicate,
// omit, or reorder a tied row the way an ambiguous ORDER BY silently did. The
// primary key tie-break mirrors the pull surface (transcripts_pull.sql), which
// already orders published_at DESC, id. The NULLS LAST handling on the optional
// metric columns and the published_at-first primary ordering are unchanged.
//
// "turns" orders by displayed_turn_count, the number a row shows: the published
// conversation turn count when measured, else the stored turn_count. The column
// is generated in the database, so the order and the display cannot disagree.
//
// "tokens" orders by discoveryTokenTotalSQL, the transcript's token total.
func discoveryOrderClause(sort string) string {
	switch sort {
	case "turns":
		return " ORDER BY t.displayed_turn_count DESC NULLS LAST, t.published_at DESC, t.id DESC"
	case "tokens":
		return " ORDER BY " + discoveryTokenTotalSQL + " DESC NULLS LAST, t.published_at DESC, t.id DESC"
	case "duration":
		return " ORDER BY t.duration_ms DESC NULLS LAST, t.published_at DESC, t.id DESC"
	default:
		return " ORDER BY t.published_at DESC, t.id DESC"
	}
}

// listDiscoverySnapshot runs the discovery total-count and the page read inside
// ONE read-only REPEATABLE READ transaction so the returned total and rows
// describe a single PostgreSQL snapshot. PostgreSQL fixes the transaction
// snapshot at its first statement, so a publish or delete committed by another
// connection after the count is taken is invisible to the subsequent page read,
// and the count can never disagree with the page contents within one response.
//
// This does NOT make offset pages fetched across SEPARATE HTTP requests stable
// under concurrent writes — that is the documented limitation of offset
// pagination and is deferred to a future cursor contract — but it removes the
// within-response count/page skew. The transaction is read-only, so it performs
// no writes and needs no governance actor GUC.
// discoverySnapshotRequest is the complete set of reads one discovery response
// is built from. They are grouped so a future read joins the same snapshot by
// construction instead of being issued on its own connection.
type discoverySnapshotRequest struct {
	countQuery      string
	countArgs       []any
	agentCountQuery string
	agentCountArgs  []any
	selectQuery     string
	selectArgs      []any
}

// discoverySnapshot is one consistent answer: the page, the matching total, and
// the agent tally for the same filters.
type discoverySnapshot struct {
	total      int64
	agentTotal int64
	rows       []sqlc.Transcript
}

func (h *Handler) listDiscoverySnapshot(ctx context.Context, request discoverySnapshotRequest) (discoverySnapshot, error) {
	tx, err := h.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return discoverySnapshot{}, fmt.Errorf("open read-only discovery snapshot transaction: %w", err)
	}
	defer rollbackTxBestEffort("discovery_snapshot", tx)

	var snapshot discoverySnapshot
	if err := tx.QueryRow(ctx, request.countQuery, request.countArgs...).Scan(&snapshot.total); err != nil {
		return discoverySnapshot{}, fmt.Errorf("read discovery total count within snapshot: %w", err)
	}
	if err := tx.QueryRow(ctx, request.agentCountQuery, request.agentCountArgs...).Scan(&snapshot.agentTotal); err != nil {
		return discoverySnapshot{}, fmt.Errorf("read discovery agent-session count within snapshot: %w", err)
	}

	// Deterministic-concurrency test synchronization point (nil in production).
	if h.discoveryReadBarrier != nil {
		h.discoveryReadBarrier()
	}

	rows, err := tx.Query(ctx, request.selectQuery, request.selectArgs...)
	if err != nil {
		return discoverySnapshot{}, fmt.Errorf("read discovery page within snapshot: %w", err)
	}
	snapshot.rows, err = pgx.CollectRows(rows, pgx.RowToStructByName[sqlc.Transcript])
	if err != nil {
		return discoverySnapshot{}, fmt.Errorf("scan discovery page within snapshot: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return discoverySnapshot{}, fmt.Errorf("commit read-only discovery snapshot transaction: %w", err)
	}
	return snapshot, nil
}

// parseListOriginScope validates the optional `origin` discovery parameter.
// An absent or empty value is the default scope (everything except agent-driven
// sessions). Any other value must name one member of the session-origin menu;
// an unrecognized value is refused rather than silently ignored, because
// silently ignoring it would return the default list while the caller believed
// it had asked for a narrower one.
func parseListOriginScope(value string) (sessionorigin.Origin, bool, error) {
	if value == "" {
		return "", false, nil
	}
	origin, err := sessionorigin.Parse(value)
	if err != nil {
		return "", false, fmt.Errorf("The origin filter on GET /api/v1/transcripts must be one of %s, or omitted to list every session except agent-driven ones. No transcripts were listed because returning the default list would answer a question you did not ask. Retry with a supported origin value or without the parameter.", sessionorigin.Menu())
	}
	return origin, true, nil
}

func (h *Handler) canViewTranscript(ctx context.Context, user *AuthUser, t sqlc.Transcript) bool {
	allowed, _ := h.transcriptViewAccess(ctx, user, t)
	return allowed
}

// transcriptViewAccess is the single transcript read policy. Association
// snapshots must distinguish failed grant reads from known nondisclosure; older
// boolean callers still fail closed through canViewTranscript.
func (h *Handler) transcriptViewAccess(ctx context.Context, user *AuthUser, t sqlc.Transcript) (bool, error) {
	if t.Visibility == "public" {
		return true, nil
	}
	if user != nil && t.OwnerID == user.PgID() {
		return true, nil
	}
	if t.Visibility == "shared" {
		// An approved share its contributor submitted while the collective was
		// public, which it still is, grants every reader, signed in or not, so
		// this runs before the anonymous refusal (migration 058).
		open, err := h.queries.TranscriptOpenToEveryReader(ctx, t.ID)
		if err != nil || open {
			return open, err
		}
		if user != nil {
			shares, err := h.queries.ListApprovedTranscriptShareGroups(ctx, t.ID)
			if err != nil {
				return false, err
			}
			allowed, err := h.canReadTranscriptGroups(ctx, user, t.ID, shares)
			if err != nil || allowed {
				return allowed, err
			}
		}
	}
	if user == nil {
		return false, nil
	}
	// A collective's owners can preview a submission while it waits for their
	// decision and its author keeps it shared. Once decided, they read it as any
	// other member does, above.
	owners, err := h.queries.ListGroupOwnersForTranscript(ctx, t.ID)
	if err != nil {
		return false, err
	}
	callerPg := user.PgID()
	for _, ownerID := range owners {
		if ownerID == callerPg {
			return true, nil
		}
	}
	return false, nil
}

// persistCommits replaces a transcript's stored git commits with the payload's
// set using the supplied Querier (which may be transaction-bound). It is
// idempotent w.r.t. re-publish: all existing commit rows for the transcript are
// DELETEd first, then the payload's commits are written in ONE batched multi-row
// upsert, replacing the prior per-row InsertTranscriptCommit
// loop's N round-trips with a single jsonb_to_recordset INSERT...ON CONFLICT.
//
// Taking a Querier (rather than reaching through h.queries) lets the caller pass
// a tx-bound *sqlc.Queries so the DELETE + INSERT are atomic (see
// inTxAs + persistCommits), while unit tests pass a mock to assert the post-state.
func persistCommits(ctx context.Context, q Querier, transcriptID pgtype.UUID, commits []schema.CommitInfo) error {
	if err := q.DeleteTranscriptCommits(ctx, transcriptID); err != nil {
		return err
	}
	// Dedup by SHA before building the single-statement payload: a multi-row
	// INSERT ... ON CONFLICT cannot affect the same (transcript_id, sha) twice in
	// one statement, so a payload with a repeated SHA would error and roll back
	// the whole commit set. Real git SHAs within one transcript are unique, but
	// deduping (last-wins, matching the upsert's DO UPDATE) preserves the prior
	// per-row loop's tolerance for a malformed payload.
	records := dedupeCommitsBySHA(schemaToCommitRecords(commits))
	if len(records) == 0 {
		// Nothing to insert; the DELETE already cleared any stale set.
		return nil
	}
	payload, err := json.Marshal(records)
	if err != nil {
		return err
	}
	return q.InsertTranscriptCommits(ctx, sqlc.InsertTranscriptCommitsParams{
		TranscriptID: transcriptID,
		Commits:      payload,
	})
}

// dedupeCommitsBySHA returns the records with duplicate SHAs collapsed to a
// single entry, keeping each SHA's LAST occurrence (matching ON CONFLICT DO
// UPDATE last-wins semantics). The relative order of the kept records is stable.
func dedupeCommitsBySHA(records []commitJSONRecord) []commitJSONRecord {
	if len(records) < 2 {
		return records
	}
	lastIdx := make(map[string]int, len(records))
	for i, r := range records {
		lastIdx[r.Sha] = i
	}
	out := make([]commitJSONRecord, 0, len(records))
	for i, r := range records {
		if lastIdx[r.Sha] == i {
			out = append(out, r)
		}
	}
	return out
}

// optionalString maps an empty string to nil (JSON null / SQL NULL).
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// optionalMillis maps unset (negative) Unix-millis to nil; 0 ms is a valid time.
// Mirrors int64ToTimestamptz's null semantics for the JSON/recordset boundary.
func optionalMillis(ms int64) *time.Time {
	if ms < 0 {
		return nil
	}
	t := time.UnixMilli(ms)
	return &t
}

// commitJSONRecord is the per-commit shape consumed by the InsertTranscriptCommits
// query's jsonb_to_recordset. Pointer fields preserve SQL NULLs across the JSON
// boundary (a nil pointer marshals to JSON null → a NULL column), which parallel
// text[]/int[] arrays cannot express. Timestamps marshal as RFC3339, which
// Postgres parses back into timestamptz.
type commitJSONRecord struct {
	CommitOrder int32      `json:"commit_order"`
	Sha         string     `json:"sha"`
	Message     *string    `json:"message"`
	AuthorName  *string    `json:"author_name"`
	AuthorEmail *string    `json:"author_email"`
	Additions   *int32     `json:"additions"`
	Deletions   *int32     `json:"deletions"`
	AuthoredAt  *time.Time `json:"authored_at"`
	CommittedAt *time.Time `json:"committed_at"`
}

func (h *Handler) linkTags(ctx context.Context, transcriptID pgtype.UUID, tagNames []string) error {
	return linkTagsWithQuerier(ctx, h.queries, transcriptID, tagNames)
}

func linkTagsWithQuerier(ctx context.Context, q Querier, transcriptID pgtype.UUID, tagNames []string) error {
	if err := q.UnlinkTranscriptTags(ctx, transcriptID); err != nil {
		return err
	}
	for _, name := range tagNames {
		name = strings.TrimSpace(strings.ToLower(name))
		if name == "" {
			continue
		}
		tag, err := q.GetOrCreateTag(ctx, name)
		if err != nil {
			return err
		}
		if err := q.LinkTranscriptTag(ctx, sqlc.LinkTranscriptTagParams{
			TranscriptID: transcriptID,
			TagID:        tag.ID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// listOwnerOrganization is one visible organization badge on a list row. It
// names no account: the row's owner field already shows its owner as the
// viewer may see them.
type listOwnerOrganization struct {
	OrgLogin  string      `json:"org_login"`
	AvatarURL pgtype.Text `json:"avatar_url"`
}

func listOwnerOrganizations(orgs []listOwnerOrganization) []listOwnerOrganization {
	if orgs == nil {
		return []listOwnerOrganization{}
	}
	return orgs
}

// listAttestation is one attestation on a list row. It names no attester; its
// organization is blank when the attester is anonymous to the viewer.
type listAttestation struct {
	TranscriptID    pgtype.UUID        `json:"transcript_id"`
	OrgLogin        string             `json:"org_login"`
	AttestationType string             `json:"attestation_type"`
	CreatedAt       pgtype.Timestamptz `json:"created_at"`
}
