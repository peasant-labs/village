package handler

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/projectname"
)

// transcriptResponse is the single public projection of a transcript row.
// Storage locations and source-machine paths remain internal database state.
type transcriptResponse struct {
	ID             pgtype.UUID        `json:"id"`
	LocalID        string             `json:"local_id"`
	Title          pgtype.Text        `json:"title"`
	Description    pgtype.Text        `json:"description"`
	Visibility     string             `json:"visibility"`
	ModelProvider  string             `json:"model_provider"`
	ModelName      pgtype.Text        `json:"model_name"`
	HarnessVersion pgtype.Text        `json:"harness_version"`
	SessionStart   pgtype.Timestamptz `json:"session_start"`
	SessionEnd     pgtype.Timestamptz `json:"session_end"`
	TurnCount      pgtype.Int4        `json:"turn_count"`
	// ConversationTurnCount is the conversation turn count as published; it is
	// null when the publishing client did not measure it. DisplayedTurnCount
	// is the number a reader is shown, resolved by the database: the
	// conversation count when measured, else turn_count. Clients print it and
	// write no fallback of their own.
	ConversationTurnCount *int64                `json:"conversation_turn_count"`
	DisplayedTurnCount    *int64                `json:"displayed_turn_count"`
	InputSubmissionCount  *int64                `json:"input_submission_count,omitempty"`
	RootSessionID         *schema.SessionID     `json:"root_session_id,omitempty"`
	Purpose               schema.SessionPurpose `json:"purpose,omitempty"`
	Relationships         json.RawMessage       `json:"relationships,omitempty"`
	TokenCount            pgtype.Int4           `json:"token_count"`
	BlobSizeBytes         pgtype.Int8           `json:"blob_size_bytes"`
	SchemaVersion         string                `json:"schema_version"`
	PublishedAt           pgtype.Timestamptz    `json:"published_at"`
	UpdatedAt             pgtype.Timestamptz    `json:"updated_at"`
	ParentSessionID       pgtype.Text           `json:"parent_session_id"`
	// ParentTranscriptID is the transcript published from ParentSessionID
	// within the same owner, when this viewer may read it, resolved at read
	// time (resolveParentTranscripts); null otherwise. It lets a reader fold a
	// child under its parent without the owner's account id.
	ParentTranscriptID *schema.TranscriptID `json:"parent_transcript_id"`
	IngestedAt         pgtype.Timestamptz   `json:"ingested_at"`
	SourceFormat       pgtype.Text          `json:"source_format"`
	GitBranch          pgtype.Text          `json:"git_branch"`
	GitRemote          pgtype.Text          `json:"git_remote"`
	ProjectHash        pgtype.Text          `json:"project_hash"`
	ProjectName        pgtype.Text          `json:"project_name"`
	ToolCallCount      pgtype.Int4          `json:"tool_call_count"`
	SubagentCount      pgtype.Int4          `json:"subagent_count"`
	DurationMs         pgtype.Int8          `json:"duration_ms"`
	// Subagents and DiagnosticsWarnings hold JSON documents stored as bytes.
	// They are json.RawMessage, never []byte: encoding/json writes a []byte as a
	// base64 string, which breaks the arrays the contract declares.
	Subagents               json.RawMessage    `json:"subagents"`
	DiagnosticsWarnings     json.RawMessage    `json:"diagnostics_warnings"`
	DiagnosticsPartial      pgtype.Bool        `json:"diagnostics_partial"`
	TokensIn                pgtype.Int8        `json:"tokens_in"`
	TokensOut               pgtype.Int8        `json:"tokens_out"`
	TitleGenerated          pgtype.Text        `json:"title_generated"`
	Outcome                 pgtype.Text        `json:"outcome"`
	FilesTouched            pgtype.Int4        `json:"files_touched"`
	LinesChanged            pgtype.Int4        `json:"lines_changed"`
	RetryLoops              pgtype.Int4        `json:"retry_loops"`
	RetryTokensWasted       pgtype.Int4        `json:"retry_tokens_wasted"`
	WithinSessionReverts    pgtype.Int4        `json:"within_session_reverts"`
	SignalDensity           pgtype.Float4      `json:"signal_density"`
	SpecQualityScore        pgtype.Float4      `json:"spec_quality_score"`
	ExplorationRatio        pgtype.Float4      `json:"exploration_ratio"`
	ScopeBreadth            pgtype.Int4        `json:"scope_breadth"`
	DiscoveryTurns          pgtype.Int4        `json:"discovery_turns"`
	M2TokenOutcomeRatio     pgtype.Float4      `json:"m2_token_outcome_ratio"`
	M3UniqueToolCount       pgtype.Int4        `json:"m3_unique_tool_count"`
	M4ErrorRecoveryCount    pgtype.Int4        `json:"m4_error_recovery_count"`
	M4ConsecutiveErrorMax   pgtype.Int4        `json:"m4_consecutive_error_max"`
	M5ContextUtilizationPct pgtype.Float4      `json:"m5_context_utilization_pct"`
	M5PeakContextTokens     pgtype.Int4        `json:"m5_peak_context_tokens"`
	M5AvgMessageTokens      pgtype.Int4        `json:"m5_avg_message_tokens"`
	M6OutputSurvivalPct     pgtype.Float4      `json:"m6_output_survival_pct"`
	M6LinesSurvived         pgtype.Int4        `json:"m6_lines_survived"`
	M6LinesTotal            pgtype.Int4        `json:"m6_lines_total"`
	M7SpecWordCount         pgtype.Int4        `json:"m7_spec_word_count"`
	M7SpecHasExamples       pgtype.Bool        `json:"m7_spec_has_examples"`
	M7SpecHasConstraints    pgtype.Bool        `json:"m7_spec_has_constraints"`
	ComputedAt              pgtype.Timestamptz `json:"computed_at"`
	ComputeVersion          pgtype.Int4        `json:"compute_version"`
	ContentHash             pgtype.Text        `json:"content_hash"`
	LicenseID               pgtype.Text        `json:"license_id"`
	// SessionOrigin says who drove the session: `user`, `agent`, or `unknown`.
	// It scopes DISCOVERY only. Clients collapse `agent` rows into a labelled
	// group instead of listing them at root level; every value still opens
	// normally from a direct link.
	SessionOrigin string `json:"session_origin"`

	// The three resolved project fields below are RENDERING answers, layered over
	// the raw project_name, project_hash and git_remote above, which stay exactly
	// as published. A client shows ProjectDisplayName instead of deriving a name
	// of its own, so every surface agrees; ProjectNameSource says which tier the
	// name came from, so an inferred label can be styled differently from an
	// owner-chosen one; ProjectRemoteLabel is the repository label, populated
	// independently of the source so it can be rendered as a subtitle even when
	// the name came from a higher tier.
	//
	// ProjectNameSource is the closed projectname.NameSource set, not a bare
	// string, so an unknown tier cannot be introduced by accident on this wire.
	//
	// All three, and the raw repository fields above, are null when the owner
	// is anonymous to this viewer (withholdRepository).
	ProjectDisplayName *string                 `json:"project_display_name"`
	ProjectNameSource  *projectname.NameSource `json:"project_name_source"`
	ProjectRemoteLabel *string                 `json:"project_remote_label"`
}

// withholdRepository removes the repository identity of a transcript whose
// owner is anonymous to the viewer: the git remote and its label name the
// repository's owner, the branch and project names describe it, and the
// project hash links one person's transcripts. Each becomes null. A profile
// owner keeps every field.
func (t transcriptResponse) withholdRepository(owner schema.VillagePublicOwner) transcriptResponse {
	if owner.IsProfile() {
		return t
	}
	t.GitBranch, t.GitRemote, t.ProjectHash, t.ProjectName = pgtype.Text{}, pgtype.Text{}, pgtype.Text{}, pgtype.Text{}
	t.ProjectDisplayName, t.ProjectNameSource, t.ProjectRemoteLabel = nil, nil, nil
	return t
}

// withParent attaches the resolved parent transcript id.
func (t transcriptResponse) withParent(parent *schema.TranscriptID) transcriptResponse {
	t.ParentTranscriptID = parent
	return t
}

// withResolvedProject attaches the resolved identity to a projected transcript.
// It is a separate step from toTranscriptResponse because resolution is a
// per-(owner, project) answer that a caller batches across a whole page, while the
// projection is per row.
func (t transcriptResponse) withResolvedProject(resolved projectname.Resolved) transcriptResponse {
	displayName, source, remoteLabel := resolved.DisplayName, resolved.Source, resolved.RemoteLabel
	t.ProjectDisplayName, t.ProjectNameSource, t.ProjectRemoteLabel = &displayName, &source, &remoteLabel
	return t
}

func toTranscriptResponse(r sqlc.Transcript) transcriptResponse {
	// A route that resolves no project identity serves the three rendering
	// fields as empty strings, as it did before they became nullable; null is
	// reserved for a withheld repository.
	emptyName, emptySource, emptyLabel := "", projectname.NameSource(""), ""
	return transcriptResponse{
		ProjectDisplayName: &emptyName, ProjectNameSource: &emptySource, ProjectRemoteLabel: &emptyLabel,
		ID: r.ID, LocalID: r.LocalID, Title: r.Title, Description: r.Description, Visibility: r.Visibility, ModelProvider: r.ModelProvider, ModelName: r.ModelName, HarnessVersion: r.HarnessVersion,
		SessionStart: r.SessionStart, SessionEnd: r.SessionEnd, TurnCount: r.TurnCount, TokenCount: r.TokenCount, BlobSizeBytes: r.BlobSizeBytes, SchemaVersion: r.SchemaVersion, PublishedAt: r.PublishedAt, UpdatedAt: r.UpdatedAt,
		ParentSessionID: r.ParentSessionID, IngestedAt: r.IngestedAt, SourceFormat: r.SourceFormat, GitBranch: r.GitBranch, GitRemote: r.GitRemote, ProjectHash: pgtype.Text{String: r.ProjectHash, Valid: true}, ProjectName: r.ProjectName,
		ToolCallCount: r.ToolCallCount, SubagentCount: r.SubagentCount, DurationMs: r.DurationMs, Subagents: jsonColumn(r.Subagents), DiagnosticsWarnings: jsonColumn(r.DiagnosticsWarnings), DiagnosticsPartial: r.DiagnosticsPartial,
		TokensIn: r.TokensIn, TokensOut: r.TokensOut, TitleGenerated: r.TitleGenerated, Outcome: r.Outcome, FilesTouched: r.FilesTouched, LinesChanged: r.LinesChanged, RetryLoops: r.RetryLoops, RetryTokensWasted: r.RetryTokensWasted,
		WithinSessionReverts: r.WithinSessionReverts, SignalDensity: r.SignalDensity, SpecQualityScore: r.SpecQualityScore, ExplorationRatio: r.ExplorationRatio, ScopeBreadth: r.ScopeBreadth, DiscoveryTurns: r.DiscoveryTurns,
		M2TokenOutcomeRatio: r.M2TokenOutcomeRatio, M3UniqueToolCount: r.M3UniqueToolCount, M4ErrorRecoveryCount: r.M4ErrorRecoveryCount, M4ConsecutiveErrorMax: r.M4ConsecutiveErrorMax,
		M5ContextUtilizationPct: r.M5ContextUtilizationPct, M5PeakContextTokens: r.M5PeakContextTokens, M5AvgMessageTokens: r.M5AvgMessageTokens, M6OutputSurvivalPct: r.M6OutputSurvivalPct,
		M6LinesSurvived: r.M6LinesSurvived, M6LinesTotal: r.M6LinesTotal, M7SpecWordCount: r.M7SpecWordCount, M7SpecHasExamples: r.M7SpecHasExamples, M7SpecHasConstraints: r.M7SpecHasConstraints,
		ComputedAt: r.ComputedAt, ComputeVersion: r.ComputeVersion, ContentHash: r.ContentHash, LicenseID: r.LicenseID,
		SessionOrigin:         r.SessionOrigin,
		InputSubmissionCount:  pgInt8ToInt64Ptr(r.InputSubmissionCount),
		ConversationTurnCount: pgInt8ToInt64Ptr(r.ConversationTurnCount),
		DisplayedTurnCount:    pgInt8ToInt64Ptr(r.DisplayedTurnCount),
		RootSessionID:         pgTextToSessionIDPtr(r.RootSessionID),
		Purpose:               schema.SessionPurpose(r.SessionPurpose.String),
		Relationships:         graphRelationshipsResponse(r.SessionRelationships),
	}
}

// These narrow composition points keep each mounted envelope wired to the one
// field-policy mapper without creating route-specific projections.
func publishTranscriptResponse(row sqlc.Transcript) transcriptResponse {
	return toTranscriptResponse(row)
}

func detailTranscriptResponse(row sqlc.Transcript, resolved projectname.Resolved) transcriptResponse {
	return toTranscriptResponse(row).withResolvedProject(resolved)
}

func updateTranscriptResponse(row sqlc.Transcript) transcriptResponse {
	return toTranscriptResponse(row)
}

func listTranscriptResponse(row sqlc.Transcript, resolved projectname.Resolved) transcriptResponse {
	return toTranscriptResponse(row).withResolvedProject(resolved)
}

// projectPageTranscriptResponse projects one row of a project page. Every row on
// that page belongs to the SAME project, so they all share one resolved identity
// rather than resolving it per row.
func projectPageTranscriptResponse(row sqlc.Transcript, resolved projectname.Resolved) transcriptResponse {
	return toTranscriptResponse(row).withResolvedProject(resolved)
}

type groupTranscriptResponse struct {
	transcriptResponse
	// Owner is the transcript's owner as the viewer may see them.
	Owner        schema.VillagePublicOwner         `json:"owner"`
	PullRequests schema.VillagePullRequestsSummary `json:"pull_requests"`
	// ContributedAt is when the transcript was submitted to this collective:
	// the share's shared_at, the time of the submission behind its approval.
	ContributedAt time.Time `json:"contributed_at"`
}

// groupTranscriptStoredRow is the stored transcript a collective library row
// was read from.
func groupTranscriptStoredRow(row sqlc.ListGroupTranscriptsRow) sqlc.Transcript {
	return sqlc.Transcript{ID: row.ID, OwnerID: row.OwnerID, ParentSessionID: row.ParentSessionID}
}

// groupTranscriptFromRow refuses a row with no contribution time rather than
// serving a substitute: readers order and date the collective by it.
func groupTranscriptFromRow(row sqlc.ListGroupTranscriptsRow, owner schema.VillagePublicOwner) (groupTranscriptResponse, error) {
	if !row.SharedAt.Valid {
		return groupTranscriptResponse{}, fmt.Errorf("collective transcript %s has no contribution time (transcript_shares.shared_at is null) in groupTranscriptFromRow; the collective read cannot order or date it; the share row is derived from transcript_share_attempts, so check that its latest attempt has a recorded_at", uuid.UUID(row.ID.Bytes).String())
	}
	dbRow := sqlc.Transcript{
		ID: row.ID, OwnerID: row.OwnerID, LocalID: row.LocalID, Title: row.Title, Description: row.Description, Visibility: row.Visibility,
		ModelProvider: row.ModelProvider, ModelName: row.ModelName, HarnessVersion: row.HarnessVersion, SessionStart: row.SessionStart, SessionEnd: row.SessionEnd,
		TurnCount: row.TurnCount, TokenCount: row.TokenCount, BlobKey: row.BlobKey, BlobSizeBytes: row.BlobSizeBytes, SchemaVersion: row.SchemaVersion,
		PublishedAt: row.PublishedAt, UpdatedAt: row.UpdatedAt, ParentSessionID: row.ParentSessionID, IngestedAt: row.IngestedAt,
		SourceFilePath: row.SourceFilePath, SourceFormat: row.SourceFormat, GitBranch: row.GitBranch, GitRemote: row.GitRemote, GitWorktree: row.GitWorktree,
		ProjectHash: row.ProjectHash, ProjectPath: row.ProjectPath, ProjectName: row.ProjectName, ToolCallCount: row.ToolCallCount, SubagentCount: row.SubagentCount,
		DurationMs: row.DurationMs, Subagents: row.Subagents, DiagnosticsWarnings: row.DiagnosticsWarnings, DiagnosticsPartial: row.DiagnosticsPartial,
		TokensIn: row.TokensIn, TokensOut: row.TokensOut, TitleGenerated: row.TitleGenerated, Outcome: row.Outcome, FilesTouched: row.FilesTouched,
		LinesChanged: row.LinesChanged, RetryLoops: row.RetryLoops, RetryTokensWasted: row.RetryTokensWasted, WithinSessionReverts: row.WithinSessionReverts,
		SignalDensity: row.SignalDensity, SpecQualityScore: row.SpecQualityScore, ExplorationRatio: row.ExplorationRatio, ScopeBreadth: row.ScopeBreadth,
		DiscoveryTurns: row.DiscoveryTurns, M2TokenOutcomeRatio: row.M2TokenOutcomeRatio, M3UniqueToolCount: row.M3UniqueToolCount,
		M4ErrorRecoveryCount: row.M4ErrorRecoveryCount, M4ConsecutiveErrorMax: row.M4ConsecutiveErrorMax, M5ContextUtilizationPct: row.M5ContextUtilizationPct,
		M5PeakContextTokens: row.M5PeakContextTokens, M5AvgMessageTokens: row.M5AvgMessageTokens, M6OutputSurvivalPct: row.M6OutputSurvivalPct,
		M6LinesSurvived: row.M6LinesSurvived, M6LinesTotal: row.M6LinesTotal, M7SpecWordCount: row.M7SpecWordCount,
		M7SpecHasExamples: row.M7SpecHasExamples, M7SpecHasConstraints: row.M7SpecHasConstraints, ComputedAt: row.ComputedAt,
		ComputeVersion: row.ComputeVersion, ContentHash: row.ContentHash, LicenseID: row.LicenseID, SessionOrigin: row.SessionOrigin,
		WrappedDataKey: row.WrappedDataKey, EncryptionAlgorithm: row.EncryptionAlgorithm, KeyVersion: row.KeyVersion,
		InputSubmissionCount: row.InputSubmissionCount, RootSessionID: row.RootSessionID,
		SessionPurpose: row.SessionPurpose, SessionRelationships: row.SessionRelationships,
		ConversationTurnCount: row.ConversationTurnCount, DisplayedTurnCount: row.DisplayedTurnCount,
	}
	return groupTranscriptResponse{
		transcriptResponse: toTranscriptResponse(dbRow),
		Owner:              owner,
		PullRequests:       emptyPullRequestsSummary(),
		ContributedAt:      row.SharedAt.Time.UTC(),
	}, nil
}

// jsonColumn serves a stored JSON column as raw JSON. An empty column serves
// null: a non-nil empty json.RawMessage does not encode.
func jsonColumn(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}
