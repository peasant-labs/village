package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/promptattach"
)

var validAcceptanceModes = map[string]bool{
	"open":          true,
	"verified_only": true,
	"curated":       true,
}

var validDataAccess = map[string]bool{
	"members_only": true,
	"contributors": true,
	"public":       true,
}

var validDeletionPolicies = map[string]bool{
	"user_choice": true,
	"mandatory":   true,
}

func (h *Handler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	var req struct {
		Name            string `json:"name"`
		Description     string `json:"description"`
		AcceptanceMode  string `json:"acceptance_mode"`
		DataAccess      string `json:"data_access"`
		LinkedGitHubOrg string `json:"linked_github_org"`
	}
	if !h.decodeContractBody(w, r, opCreateGroup, &req) {
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "Name is required")
		return
	}
	if req.AcceptanceMode != "" && !validAcceptanceModes[req.AcceptanceMode] {
		writeError(w, http.StatusBadRequest, "Invalid acceptance mode")
		return
	}
	if req.DataAccess != "" && !validDataAccess[req.DataAccess] {
		writeError(w, http.StatusBadRequest, "Invalid data access policy")
		return
	}

	acceptanceMode := req.AcceptanceMode
	if acceptanceMode == "" {
		acceptanceMode = "open"
	}
	dataAccess := req.DataAccess
	if dataAccess == "" {
		dataAccess = "members_only"
	}

	// An omitted, null, or empty linked_github_org all decode to "" and mean no
	// organization, as on update.
	linkedOrg := pgtype.Text{Valid: false}
	if trimmed := strings.TrimSpace(req.LinkedGitHubOrg); trimmed != "" {
		// Caller must be a member of this org. Publishing it is not required:
		// the link is a claim about membership, and membership is what the
		// server holds (see org_membership.go).
		ok, err := hasOrgMembership(r.Context(), h.queries, user.PgID(), trimmed)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to verify org membership")
			return
		}
		if !ok {
			writeError(w, http.StatusBadRequest, "You must be a member of the GitHub organization to link this collective to it")
			return
		}
		linkedOrg = pgtype.Text{String: trimmed, Valid: true}
	}

	group, err := h.queries.CreateGroup(r.Context(), sqlc.CreateGroupParams{
		Name:            req.Name,
		Description:     toPgText(req.Description),
		CreatedBy:       user.PgID(),
		AcceptanceMode:  acceptanceMode,
		DataAccess:      dataAccess,
		LinkedGithubOrg: linkedOrg,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create group")
		return
	}

	if err := h.queries.AddGroupCreator(r.Context(), sqlc.AddGroupCreatorParams{
		GroupID: group.ID,
		UserID:  user.PgID(),
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "The collective was created, but you could not be recorded as its owner; retry the request")
		return
	}

	response, err := collectiveWithItsCreator(r.Context(), h, user, group, groupCreatedBy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "The collective was created, but its creator could not be shown; reload the collective")
		return
	}
	writeJSON(w, http.StatusCreated, response)
}

func groupCreatedBy(g sqlc.Group) pgtype.UUID { return g.CreatedBy }

func (h *Handler) ListGroups(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	groups, err := h.queries.ListUserGroups(r.Context(), user.PgID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list groups")
		return
	}
	response, err := collectivesWithCreators(r.Context(), h, user, groups, func(g sqlc.ListUserGroupsRow) pgtype.UUID { return g.CreatedBy })
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the creators of your collectives")
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// ListVisibleGroups returns every collective the caller may see, whether or not
// they belong to it. GET /groups/visible (AuthRequired).
//
// It is deliberately a separate route from GET /groups rather than a widening
// of it. The two answer different questions and both have callers: this one
// answers "which collectives may I see", which is what a person browsing
// collectives is asking, while GET /groups answers "which collectives do I
// belong to", which is what a person choosing where to contribute is asking.
// Widening the older route would have silently offered non-members' collectives
// to the contribute picker.
//
// Rows for a collective the caller only sees through the public or open rule
// carry a null role and a null member_since. A consumer must treat those as
// "not a member" rather than as a missing value.
func (h *Handler) ListVisibleGroups(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized,
			"Cannot list the collectives you can see: this request carries no signed-in identity, and the visible set "+
				"depends on which collectives you belong to. Sign in and retry.")
		return
	}
	groups, err := h.queries.ListVisibleGroups(r.Context(), user.PgID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list groups")
		return
	}
	response, err := collectivesWithCreators(r.Context(), h, user, groups, func(g sqlc.ListVisibleGroupsRow) pgtype.UUID { return g.CreatedBy })
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the creators of the visible collectives")
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) ListPublicGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := h.queries.ListAllGroups(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list groups")
		return
	}
	if groups == nil {
		groups = []sqlc.ListAllGroupsRow{}
	}
	writeJSON(w, http.StatusOK, groups)
}

// collectiveSummary is the wire shape returned by SearchCollectives and the
// extended GetOrg response. We hand-shape it so JSON keys are stable
// regardless of the underlying sqlc row column ordering.
type collectiveSummary struct {
	ID              pgtype.UUID `json:"id"`
	Name            string      `json:"name"`
	Description     pgtype.Text `json:"description"`
	LinkedGithubOrg pgtype.Text `json:"linked_github_org"`
	MemberCount     int32       `json:"member_count"`
	TranscriptCount int32       `json:"transcript_count"`
}

// SearchCollectives returns collectives matching the query, filtered to those
// the caller can see. GET /groups/search?q=<query>&limit=<n> (AuthOptional).
func (h *Handler) SearchCollectives(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context()) // may be nil (AuthOptional)

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeJSON(w, http.StatusOK, map[string]any{"collectives": []any{}})
		return
	}

	limit := int32(10)
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			if parsed > 50 {
				parsed = 50
			}
			limit = int32(parsed)
		}
	}

	// Caller user_id: pgtype.UUID with Valid: false serializes to NULL for the
	// "OR caller is a member" branch, so unauthenticated callers only see
	// public / open collectives.
	var callerID pgtype.UUID
	if user != nil {
		callerID = user.PgID()
	}

	rows, err := h.queries.SearchCollectives(r.Context(), sqlc.SearchCollectivesParams{
		Column1: pgtype.Text{String: query, Valid: true},
		UserID:  callerID,
		Limit:   limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to search collectives")
		return
	}

	out := make([]collectiveSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, collectiveSummary{
			ID:              row.ID,
			Name:            row.Name,
			Description:     row.Description,
			LinkedGithubOrg: row.LinkedGithubOrg,
			MemberCount:     row.MemberCount,
			TranscriptCount: row.TranscriptCount,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"collectives": out})
}

// readsOnlyThroughPublicGrant reports whether a viewer reads a collective's
// transcripts only because its data_access is public: they are not one of its
// owners or members, so its lists and counts give them only the rows they can
// open, which are the public ones, their own, and those
// share_opens_to_every_reader opens (migration 058). A contributor is such a
// viewer.
func readsOnlyThroughPublicGrant(role string, dataAccess string) bool {
	return dataAccess == string(schema.VillageCollectiveDataAccessPublic) && !readsApprovedShares(role, dataAccess)
}

// canReadData determines whether a user with the given role can browse the
// group's pooled dataset based on the group's data_access policy.
func canReadData(role string, dataAccess string) bool {
	switch dataAccess {
	case "public":
		return true
	case "contributors":
		return role == "contributor" || role == "member" || role == "owner"
	default: // "members_only"
		return role == "member" || role == "owner"
	}
}

func (h *Handler) GetGroup(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "grouped" {
		h.getCollectiveGrouped(w, r)
		return
	}
	user := GetUser(r.Context()) // may be nil (AuthOptional)
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	pgID := toPgUUID(id)

	group, err := h.queries.GetGroupByID(r.Context(), pgID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Group not found")
		} else {
			writeError(w, http.StatusInternalServerError, "Collective metadata could not be loaded because its lookup failed. No metadata was returned; retry the request. If the failure persists, ask an operator to check database connectivity.")
		}
		return
	}

	// Determine caller's role in the group
	yourRole := ""
	if user != nil {
		member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
			GroupID: pgID,
			UserID:  user.PgID(),
		})
		if err == nil {
			yourRole = member.Role
		}
	}

	canRead := canReadData(yourRole, group.DataAccess)
	publicGrantOnly := readsOnlyThroughPublicGrant(yourRole, group.DataAccess)

	people, err := h.collectivePeopleFor(r.Context(), user, pgID, yourRole == "owner", publicGrantOnly)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Collective members could not be loaded because the roster or profile visibility lookup failed. No collective was returned; retry the request.")
		return
	}
	stats, _ := h.queries.GetGroupTranscriptStats(r.Context(), sqlc.GetGroupTranscriptStatsParams{GroupID: pgID, PublicGrantOnly: publicGrantOnly, ViewerID: viewerID(user)})
	pullRequestCount, err := h.collectivePullRequestCountFor(r.Context(), user, pgID, canRead, publicGrantOnly)
	if err != nil {
		// Refused rather than served as zero: the page would otherwise say the
		// collective has no pull requests.
		writeError(w, http.StatusInternalServerError, "Could not read the collective's pull requests; retry the request")
		return
	}
	models, _ := h.queries.ListGroupModelBreakdown(r.Context(), sqlc.ListGroupModelBreakdownParams{GroupID: pgID, PublicGrantOnly: publicGrantOnly, ViewerID: viewerID(user)})

	groupStats := collectiveTranscriptStats(stats, pullRequestCount)

	groupRecord, err := collectiveWithItsCreator(r.Context(), h, user, group, groupCreatedBy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Collective metadata could not be loaded because its creator could not be resolved. No metadata was returned; retry the request.")
		return
	}
	resp := map[string]any{
		"group":        groupRecord,
		"members":      people.Members,
		"stats":        groupStats,
		"models":       models,
		"contributors": people.Contributors,
		"can_read":     canRead,
		"your_role":    yourRole,
	}

	if yourRole == "owner" {
		resp["pending_members"] = people.PendingMembers
	}

	// Only include transcripts if the caller can read data
	if canRead {
		limit := int32(20)
		if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 {
			limit = int32(l)
		}
		offset := int32(0)
		if o, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && o >= 0 {
			offset = int32(o)
		}
		// limit and offset count root sessions; each root comes with its
		// child sessions.
		transcriptRows, err := h.queries.ListGroupTranscripts(r.Context(), sqlc.ListGroupTranscriptsParams{
			GroupID:         pgID,
			Limit:           limit,
			Offset:          offset,
			PublicGrantOnly: publicGrantOnly,
			ViewerID:        viewerID(user),
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not read the collective's transcripts; retry the request")
			return
		}
		ids := make([]pgtype.UUID, 0, len(transcriptRows))
		for _, row := range transcriptRows {
			ids = append(ids, row.ID)
		}
		summaries, err := h.pullRequestSummaries(r.Context(), user, ids)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not read the pull requests of the collective's transcripts; retry the request")
			return
		}
		ownerIDs := make([]pgtype.UUID, 0, len(transcriptRows))
		for _, row := range transcriptRows {
			ownerIDs = append(ownerIDs, row.OwnerID)
		}
		owners, err := h.resolvePublicOwners(r.Context(), user, ownerIDs)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not read the owners of the collective's transcripts; retry the request")
			return
		}
		stored := make([]sqlc.Transcript, 0, len(transcriptRows))
		for _, row := range transcriptRows {
			stored = append(stored, groupTranscriptStoredRow(row))
		}
		parents, err := h.resolveParentTranscriptsOf(r.Context(), user, stored)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not resolve the parent sessions of the collective's transcripts; retry the request")
			return
		}
		transcripts := make([]groupTranscriptResponse, 0, len(transcriptRows))
		for _, row := range transcriptRows {
			transcript, err := groupTranscriptFromRow(row, owners.of(row.OwnerID))
			if err != nil {
				slog.ErrorContext(r.Context(), "collective transcript row refused", "error", err)
				writeError(w, http.StatusInternalServerError, "A transcript of this collective has no contribution time, so the list could not be ordered. No transcripts were returned; retry the request, and report it if it persists.")
				return
			}
			transcript.transcriptResponse = transcript.transcriptResponse.withParent(parents.of(row.ID)).withholdRepository(transcript.Owner)
			transcript.PullRequests = summaries[row.ID]
			transcripts = append(transcripts, transcript)
		}
		resp["transcripts"] = transcripts
	} else {
		resp["transcripts"] = []any{}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	accessChanged := false
	h.mutateCollective(w, r, func(scoped *Handler, w http.ResponseWriter, r *http.Request) {
		accessChanged = scoped.updateGroupLocked(w, r)
	}, func() bool { return accessChanged })
}

// updateGroupLocked reports whether it changed who may read the collective's
// transcripts. No other setting reaches a posted check's answer.
func (h *Handler) updateGroupLocked(w http.ResponseWriter, r *http.Request) (accessChanged bool) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	pgID := toPgUUID(id)
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil || member.Role != "owner" {
		writeError(w, http.StatusForbidden, "Owner access required")
		return
	}

	// Every field is optional and an omitted one keeps its stored value, so the
	// settings page can save one field at a time. Name and description are
	// pointers for that reason: a nil pointer is "not sent", while a sent value
	// is written as before (an empty description clears it).
	var req struct {
		Name                     *string `json:"name"`
		Description              *string `json:"description"`
		DataAccess               string  `json:"data_access"`
		AcceptanceMode           string  `json:"acceptance_mode"`
		LinkedGitHubOrg          *string `json:"linked_github_org"`
		DisplayMembers           *bool   `json:"display_members"`
		TranscriptDeletionPolicy string  `json:"transcript_deletion_policy"`
		PostPromptsCheck         *bool   `json:"post_prompts_check"`
		PromptsCheckMode         string  `json:"prompts_check_mode"`
	}
	if !h.decodeContractBody(w, r, opUpdateGroup, &req) {
		return
	}
	if req.DataAccess != "" && !validDataAccess[req.DataAccess] {
		writeError(w, http.StatusBadRequest, "Invalid data access policy")
		return
	}
	if req.AcceptanceMode != "" && !validAcceptanceModes[req.AcceptanceMode] {
		writeError(w, http.StatusBadRequest, "Invalid acceptance mode")
		return
	}
	if req.TranscriptDeletionPolicy != "" && !validDeletionPolicies[req.TranscriptDeletionPolicy] {
		writeError(w, http.StatusBadRequest, "Invalid transcript deletion policy")
		return
	}
	// The check mode is a closed menu shared with the attachment lifecycle; a
	// value outside it must be refused before any write rather than reaching the
	// database CHECK.
	if req.PromptsCheckMode != "" {
		if err := promptattach.CheckMode(req.PromptsCheckMode).Validate(); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid prompts check mode; it must be one of "+promptattach.CheckModeMenu())
			return
		}
	}

	// Fetch current group to use existing values if not provided.
	currentGroup, err := h.queries.GetGroupByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Group not found")
		return
	}
	name := currentGroup.Name
	if req.Name != nil {
		name = *req.Name
	}
	description := currentGroup.Description
	if req.Description != nil {
		description = toPgText(*req.Description)
	}
	dataAccess := req.DataAccess
	if dataAccess == "" {
		dataAccess = currentGroup.DataAccess
	}
	acceptanceMode := req.AcceptanceMode
	if acceptanceMode == "" {
		acceptanceMode = currentGroup.AcceptanceMode
	}
	displayMembers := currentGroup.DisplayMembers
	if req.DisplayMembers != nil {
		displayMembers = *req.DisplayMembers
	}
	deletionPolicy := currentGroup.TranscriptDeletionPolicy
	if req.TranscriptDeletionPolicy != "" {
		deletionPolicy = req.TranscriptDeletionPolicy
	}
	postPromptsCheck := currentGroup.PostPromptsCheck
	if req.PostPromptsCheck != nil {
		postPromptsCheck = *req.PostPromptsCheck
	}
	promptsCheckMode := currentGroup.PromptsCheckMode
	if req.PromptsCheckMode != "" {
		promptsCheckMode = req.PromptsCheckMode
	}

	// linked_github_org: nil pointer => no change; non-nil empty => clear;
	// non-nil non-empty => set (after validation against the caller's membership).
	linkedOrg := currentGroup.LinkedGithubOrg
	if req.LinkedGitHubOrg != nil {
		trimmed := strings.TrimSpace(*req.LinkedGitHubOrg)
		if trimmed == "" {
			linkedOrg = pgtype.Text{Valid: false}
		} else {
			ok, err := hasOrgMembership(r.Context(), h.queries, user.PgID(), trimmed)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to verify org membership")
				return
			}
			if !ok {
				writeError(w, http.StatusBadRequest, "You must be a member of the GitHub organization to link this collective to it")
				return
			}
			linkedOrg = pgtype.Text{String: trimmed, Valid: true}
		}
	}

	group, err := h.queries.UpdateGroup(r.Context(), sqlc.UpdateGroupParams{
		ID:                       pgID,
		Name:                     name,
		Description:              description,
		DataAccess:               dataAccess,
		AcceptanceMode:           acceptanceMode,
		LinkedGithubOrg:          linkedOrg,
		DisplayMembers:           displayMembers,
		TranscriptDeletionPolicy: deletionPolicy,
		PostPromptsCheck:         postPromptsCheck,
		PromptsCheckMode:         promptsCheckMode,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update group")
		return
	}

	response, err := collectiveWithItsCreator(r.Context(), h, GetUser(r.Context()), group, groupCreatedBy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "The collective was updated, but its creator could not be shown; reload the collective")
		return
	}
	writeJSON(w, http.StatusOK, response)
	return dataAccess != currentGroup.DataAccess
}

func (h *Handler) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).deleteGroupLocked, nil)
}

func (h *Handler) deleteGroupLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	pgID := toPgUUID(id)
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil || member.Role != "owner" {
		writeError(w, http.StatusForbidden, "Owner access required")
		return
	}

	if err := h.queries.DeleteGroup(r.Context(), pgID); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to delete group")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ListPendingShares returns pending transcript shares for a curated collective.
// GET /groups/{id}/pending (AuthRequired, owner only)
func (h *Handler) ListPendingShares(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "grouped" {
		h.listCollectiveGrouped(w, r, GroupedRoutePending)
		return
	}
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	pgID := toPgUUID(id)
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil || member.Role != "owner" {
		writeError(w, http.StatusForbidden, "Owner access required")
		return
	}

	pending, err := h.queries.ListPendingGroupShares(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list pending shares")
		return
	}
	ownerIDs := make([]pgtype.UUID, 0, len(pending))
	for _, row := range pending {
		ownerIDs = append(ownerIDs, row.OwnerID)
	}
	owners, err := h.resolvePublicOwners(r.Context(), user, ownerIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the submitters of pending shares")
		return
	}
	lookups := make([]parentLookup, 0, len(pending))
	for _, row := range pending {
		lookups = append(lookups, parentLookup{Child: row.TranscriptID, Owner: row.OwnerID, ParentSessionID: row.ParentSessionID})
	}
	parents, err := h.resolveParentTranscripts(r.Context(), user, lookups)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the parent sessions of pending shares")
		return
	}
	response := make([]pendingShareResponse, 0, len(pending))
	for _, row := range pending {
		owner := owners.of(row.OwnerID)
		entry := pendingShareResponse{
			TranscriptID: row.TranscriptID, Title: row.Title, ModelProvider: row.ModelProvider,
			Owner: owner, LocalID: row.LocalID, ParentSessionID: row.ParentSessionID,
			ParentTranscriptID: parents.of(row.TranscriptID),
			ProjectHash:        pgtype.Text{String: row.ProjectHash, Valid: true}, ProjectName: row.ProjectName, Branch: row.Branch, SharedAt: row.SharedAt,
		}
		if !owner.IsProfile() {
			entry.ProjectHash, entry.ProjectName, entry.Branch = pgtype.Text{}, pgtype.Text{}, pgtype.Text{}
		}
		response = append(response, entry)
	}
	writeJSON(w, http.StatusOK, response)
}

// pendingShareResponse is one flat review-queue row: the submission and its
// submitter as the reviewing owner may see them.
type pendingShareResponse struct {
	TranscriptID    pgtype.UUID               `json:"transcript_id"`
	Title           pgtype.Text               `json:"title"`
	ModelProvider   string                    `json:"model_provider"`
	Owner           schema.VillagePublicOwner `json:"owner"`
	LocalID         string                    `json:"local_id"`
	ParentSessionID pgtype.Text               `json:"parent_session_id"`
	// ParentTranscriptID: see transcriptResponse.ParentTranscriptID.
	ParentTranscriptID *schema.TranscriptID `json:"parent_transcript_id"`
	// The three repository fields are null when the submitter is anonymous
	// to the reviewer (withholdRepository).
	ProjectHash pgtype.Text        `json:"project_hash"`
	ProjectName pgtype.Text        `json:"project_name"`
	Branch      pgtype.Text        `json:"branch"`
	SharedAt    pgtype.Timestamptz `json:"shared_at"`
}

// myShareResponse is one flat row of the caller's own submissions to a
// collective. Owner is the caller's own profile.
type myShareResponse struct {
	ID            pgtype.UUID        `json:"id"`
	Title         pgtype.Text        `json:"title"`
	ModelProvider string             `json:"model_provider"`
	ModelName     pgtype.Text        `json:"model_name"`
	Visibility    string             `json:"visibility"`
	PublishedAt   pgtype.Timestamptz `json:"published_at"`
	TurnCount     pgtype.Int4        `json:"turn_count"`
	// See transcriptResponse.ConversationTurnCount and DisplayedTurnCount.
	ConversationTurnCount *int64                    `json:"conversation_turn_count"`
	DisplayedTurnCount    *int64                    `json:"displayed_turn_count"`
	TokensIn              pgtype.Int8               `json:"tokens_in"`
	TokensOut             pgtype.Int8               `json:"tokens_out"`
	Owner                 schema.VillagePublicOwner `json:"owner"`
	LocalID               string                    `json:"local_id"`
	ParentSessionID       pgtype.Text               `json:"parent_session_id"`
	// ParentTranscriptID: see transcriptResponse.ParentTranscriptID.
	ParentTranscriptID *schema.TranscriptID `json:"parent_transcript_id"`
	Status             string               `json:"status"`
	SharedAt           pgtype.Timestamptz   `json:"shared_at"`
}

// privateSubmissionRefusal is what a collective's owner is told when the author
// made a transcript private while its submission waited.
const privateSubmissionRefusal = "This transcript is no longer available to review, because its author made it private. Nothing was decided. It returns to the waiting list if the author shares it again."

// ReviewShare approves or rejects a pending transcript share.
// PATCH /groups/{id}/shares/{transcriptID} (AuthRequired, owner only)
func (h *Handler) ReviewShare(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).reviewShareLocked, grantsAlwaysMove)
}

func (h *Handler) reviewShareLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}
	transcriptID, err := uuid.Parse(chi.URLParam(r, "transcriptID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	pgID := toPgUUID(id)
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil || member.Role != "owner" {
		writeError(w, http.StatusForbidden, "Owner access required")
		return
	}

	var req struct {
		Status string `json:"status"`
	}
	if !h.decodeContractBody(w, r, opReviewShare, &req) {
		return
	}
	if req.Status != "approved" && req.Status != "rejected" {
		writeError(w, http.StatusBadRequest, "Status must be 'approved' or 'rejected'")
		return
	}

	// decided_by records the moderator on the attempt itself. Sharing is not a
	// licence or visibility change, so it does not cross the governance-audit
	// axis and needs no actor GUC; the decision is attributed on the row.
	decided, err := h.queries.UpdateShareStatus(r.Context(), sqlc.UpdateShareStatusParams{
		TranscriptID: toPgUUID(transcriptID),
		GroupID:      pgID,
		Status:       req.Status,
		DecidedBy:    user.PgID(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update share status")
		return
	}
	if decided == 0 {
		// A submission still waiting was left undecided only because its
		// transcript is private. Anything else was decided before, or never
		// submitted here, and answers as it always has.
		latest, err := h.queries.GetLatestShareAttempt(r.Context(), sqlc.GetLatestShareAttemptParams{
			TranscriptID: toPgUUID(transcriptID), GroupID: pgID,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusInternalServerError, "Failed to read the submission after deciding it")
			return
		}
		if err == nil && latest.Status == string(ShareStatusPending) {
			writeError(w, http.StatusForbidden, privateSubmissionRefusal)
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": req.Status})
}

// batchReviewRequest is the body of PATCH /groups/{id}/shares: the ids the
// reviewer decided in one action, and the single decision applied to all of
// them. One request carries ONE decision - approving some rows and rejecting
// others is two actions, and mixing them in one body would make the response's
// two lists ambiguous about which decision a row received.
type batchReviewRequest struct {
	TranscriptIDs []string `json:"transcript_ids"`
	Status        string   `json:"status"`
}

// batchReviewResponse tells the reviewer what their action actually did.
// Decided names the submissions this request moved out of the queue.
// AlreadyDecided names every requested id that did not move: another reviewer
// decided it between the page loading and this click, its author made it
// private, it was never submitted to this collective, or it belongs to a
// different collective entirely. They all read the same way to the caller -
// the row is stale, refetch - and keeping them one list is deliberate: telling
// them apart would answer questions about other collectives' contents to
// someone who only proved they own THIS one.
type batchReviewResponse struct {
	Decided        []string `json:"decided"`
	AlreadyDecided []string `json:"already_decided"`
}

// BatchReviewShares approves or rejects many pending submissions in one action.
// PATCH /groups/{id}/shares (AuthRequired, owner only)
//
// This is the review counterpart of BatchShareProject (which submits). It
// decides attempts and nothing else: a decision is not a licence or visibility
// change, so - exactly as in the single-row ReviewShare - it does not cross the
// governance-audit axis, needs no actor GUC, and never mutates transcript
// visibility. The decision is attributed on each attempt row by decided_by.
func (h *Handler) BatchReviewShares(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).batchReviewSharesLocked, grantsAlwaysMove)
}

func (h *Handler) batchReviewSharesLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}
	pgID := toPgUUID(id)
	if !h.requireGroupOwner(w, r, pgID) {
		return
	}

	var req batchReviewRequest
	if !h.decodeContractBody(w, r, opBatchReviewShares, &req) {
		return
	}
	if req.Status != "approved" && req.Status != "rejected" {
		writeError(w, http.StatusBadRequest, "Status must be 'approved' or 'rejected'")
		return
	}

	// Every id is parsed before anything is decided, so a single malformed id
	// is refused as a bad request rather than silently dropped from a batch the
	// reviewer believes they applied in full.
	requested := make([]pgtype.UUID, 0, len(req.TranscriptIDs))
	for _, raw := range req.TranscriptIDs {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid transcript ID: "+raw)
			return
		}
		requested = append(requested, toPgUUID(parsed))
	}

	// An empty selection is a no-op, not an error: the client's own guard is
	// the primary one, and answering the empty question honestly is cheaper
	// and clearer than a refusal the UI would have to explain.
	if len(requested) == 0 {
		writeJSON(w, http.StatusOK, batchReviewResponse{Decided: []string{}, AlreadyDecided: []string{}})
		return
	}

	decidedIDs, err := h.queries.BatchUpdateShareStatus(r.Context(), sqlc.BatchUpdateShareStatusParams{
		Status:        req.Status,
		DecidedBy:     user.PgID(),
		TranscriptIds: requested,
		GroupID:       pgID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update share statuses")
		return
	}

	decidedSet := make(map[string]bool, len(decidedIDs))
	decided := make([]string, 0, len(decidedIDs))
	for _, pgUUID := range decidedIDs {
		asString := uuid.UUID(pgUUID.Bytes).String()
		decidedSet[asString] = true
		decided = append(decided, asString)
	}
	// The response echoes the CALLER's ids in the caller's own order, so a row
	// the client sent can always be matched back by string equality without
	// the client having to normalise a UUID's spelling.
	alreadyDecided := make([]string, 0)
	for i, pgUUID := range requested {
		if !decidedSet[uuid.UUID(pgUUID.Bytes).String()] {
			alreadyDecided = append(alreadyDecided, req.TranscriptIDs[i])
		}
	}

	writeJSON(w, http.StatusOK, batchReviewResponse{Decided: decided, AlreadyDecided: alreadyDecided})
}

// JoinGroup allows a logged-in user to self-join an open-acceptance collective
// as a contributor. POST /groups/{id}/join (AuthRequired)
func (h *Handler) JoinGroup(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).joinGroupLocked, grantsAlwaysMove)
}

func (h *Handler) joinGroupLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	pgID := toPgUUID(id)
	group, err := h.queries.GetGroupByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Group not found")
		return
	}

	switch schema.VillageGroupAcceptanceMode(group.AcceptanceMode) {
	case schema.VillageGroupAcceptanceOpen:
		// anyone may join
	case schema.VillageGroupAcceptanceVerifiedOnly:
		// If the collective is linked to a specific GitHub org, require
		// MEMBERSHIP of that org. Otherwise require any org on record.
		// Publishing the affiliation is not required (see org_membership.go).
		if group.LinkedGithubOrg.Valid && group.LinkedGithubOrg.String != "" {
			ok, err := hasOrgMembership(r.Context(), h.queries, user.PgID(), group.LinkedGithubOrg.String)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to verify org membership")
				return
			}
			if !ok {
				writeError(w, http.StatusForbidden, "This collective requires membership of @"+group.LinkedGithubOrg.String)
				return
			}
		} else {
			anyOrg, err := hasAnyOrgMembership(r.Context(), h.queries, user.PgID())
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to verify org membership")
				return
			}
			if !anyOrg {
				writeError(w, http.StatusForbidden, "This collective requires a GitHub organization membership")
				return
			}
		}
	default:
		writeError(w, http.StatusForbidden, "This collective requires an invitation to join")
		return
	}

	// Check if already a member
	_, err = h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err == nil {
		writeError(w, http.StatusConflict, "Already a member of this collective")
		return
	}

	err = h.queries.JoinGroupSelf(r.Context(), sqlc.JoinGroupSelfParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to join group")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "joined", "role": "contributor"})
}

// PromoteMember changes a member's role. Only owners can promote/demote.
// PATCH /groups/{id}/members/{userID}/role (AuthRequired)
func (h *Handler) PromoteMember(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).promoteMemberLocked, grantsAlwaysMove)
}

func (h *Handler) promoteMemberLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}
	targetID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}

	pgID := toPgUUID(id)

	// Verify caller is owner
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil || member.Role != "owner" {
		writeError(w, http.StatusForbidden, "Owner access required")
		return
	}

	var req struct {
		Role string `json:"role"`
	}
	if !h.decodeContractBody(w, r, opUpdateGroupMemberRole, &req) {
		return
	}
	if req.Role != "contributor" && req.Role != "member" {
		writeError(w, http.StatusBadRequest, "Role must be 'contributor' or 'member'")
		return
	}

	// Verify target is actually a member of the group
	pgTargetID := toPgUUID(targetID)
	target, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  pgTargetID,
	})
	if err != nil {
		writeError(w, http.StatusNotFound, "User is not a member of this group")
		return
	}
	// The creator's membership is recorded as the creator's, which is an
	// owner's; it is not changed to another role here.
	if target.Origin == originCreator {
		writeError(w, http.StatusBadRequest, "The collective's creator stays an owner; their role cannot be changed")
		return
	}

	err = h.queries.UpdateMemberRole(r.Context(), sqlc.UpdateMemberRoleParams{
		GroupID: pgID,
		UserID:  pgTargetID,
		Role:    req.Role,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update role")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "updated", "role": req.Role})
}

// RemoveGroupTranscript revokes a transcript's contribution to a collective.
// The transcript itself survives in its owner's library; only the
// transcript_shares row is deleted. Owner-only.
// DELETE /groups/{id}/transcripts/{transcriptID} (AuthRequired)
func (h *Handler) RemoveGroupTranscript(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).removeGroupTranscriptLocked, grantsAlwaysMove)
}

func (h *Handler) removeGroupTranscriptLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}
	transcriptID, err := uuid.Parse(chi.URLParam(r, "transcriptID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	pgID := toPgUUID(id)
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: pgID,
		UserID:  user.PgID(),
	})
	if err != nil || member.Role != "owner" {
		writeError(w, http.StatusForbidden, "Owner access required")
		return
	}

	if err := h.queries.RemoveGroupTranscript(r.Context(), sqlc.RemoveGroupTranscriptParams{
		GroupID:      pgID,
		TranscriptID: toPgUUID(transcriptID),
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to remove transcript from collective")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

func (h *Handler) RemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	h.mutateCollective(w, r, (*Handler).removeGroupMemberLocked, grantsAlwaysMove)
}

func (h *Handler) removeGroupMemberLocked(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}
	targetID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}

	pgID := toPgUUID(id)
	pgTargetID := toPgUUID(targetID)

	if targetID != user.ID {
		member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
			GroupID: pgID,
			UserID:  user.PgID(),
		})
		if err != nil || member.Role != "owner" {
			writeError(w, http.StatusForbidden, "Owner access required")
			return
		}
	}

	// The creator's membership is never removed, by another owner or by the
	// creator: a collective always keeps the owner who made it. The creator
	// may delete the collective instead. Deleting the collective or the
	// creator's account still removes the row through the database cascade.
	target, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{GroupID: pgID, UserID: pgTargetID})
	switch {
	case err == nil && target.Origin == originCreator:
		writeError(w, http.StatusBadRequest, creatorStaysMessage(targetID == user.ID))
		return
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusInternalServerError, "Could not read the membership; nobody was removed. Retry the request.")
		return
	}

	// Resolve whether the departing user's transcripts should be retracted.
	// Mandatory policy always wins; otherwise the client passes ?retract=true
	// to opt in (from the leave-collective modal).
	// A collective that can't be read stops the removal: going on would leave
	// the transcripts in a collective that promises to take them out.
	group, err := h.queries.GetGroupByID(r.Context(), pgID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "Collective not found; nobody was removed.")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "Could not read what this collective does with a leaving member's transcripts; nobody was removed. Retry the request.")
		return
	}
	retract := r.URL.Query().Get("retract") == "true" || group.TranscriptDeletionPolicy == "mandatory"

	err = h.queries.RemoveGroupMember(r.Context(), sqlc.RemoveGroupMemberParams{
		GroupID: pgID,
		UserID:  pgTargetID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to remove member")
		return
	}

	if retract {
		if err := h.queries.RetractUserSharesInGroup(r.Context(), sqlc.RetractUserSharesInGroupParams{
			GroupID: pgID,
			OwnerID: pgTargetID,
		}); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not retract the member's transcripts; the membership operation was rolled back. Retry the removal.")
			return
		}
		h.purgeOwnerContent(pgTargetID, purgeUnshare)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "removed",
		"retracted": retract,
	})
}

// ListMyGroupShares returns the calling user's own transcripts contributed to
// the given collective (both approved and pending). Used by the "Your
// contributions" card and the leave-collective modal.
// GET /groups/{id}/my-shares (AuthRequired)
func (h *Handler) ListMyGroupShares(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "grouped" {
		h.listCollectiveGrouped(w, r, GroupedRouteMyShares)
		return
	}
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	rows, err := h.queries.ListUserSharesInGroup(r.Context(), sqlc.ListUserSharesInGroupParams{
		GroupID: toPgUUID(id),
		OwnerID: user.PgID(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list your shares")
		return
	}
	// Every row is the caller's own, so the owner is the caller as they see
	// themselves, resolved through the same read as every other owner.
	owner, err := h.resolvePublicOwner(r.Context(), user, user.PgID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve your profile for your shares")
		return
	}
	lookups := make([]parentLookup, 0, len(rows))
	for _, row := range rows {
		lookups = append(lookups, parentLookup{Child: row.ID, Owner: row.OwnerID, ParentSessionID: row.ParentSessionID})
	}
	parents, err := h.resolveParentTranscripts(r.Context(), user, lookups)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the parent sessions of your shares")
		return
	}
	response := make([]myShareResponse, 0, len(rows))
	for _, row := range rows {
		response = append(response, myShareResponse{
			ID: row.ID, Title: row.Title, ModelProvider: row.ModelProvider, ModelName: row.ModelName,
			Visibility: row.Visibility, PublishedAt: row.PublishedAt, TurnCount: row.TurnCount,
			ConversationTurnCount: pgInt8ToInt64Ptr(row.ConversationTurnCount), DisplayedTurnCount: pgInt8ToInt64Ptr(row.DisplayedTurnCount),
			TokensIn: row.TokensIn, TokensOut: row.TokensOut, Owner: owner, LocalID: row.LocalID,
			ParentSessionID: row.ParentSessionID, ParentTranscriptID: parents.of(row.ID), Status: row.Status, SharedAt: row.SharedAt,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

// contributedCollective is the wire shape of one row of a person's own
// contributions. The four counters do not measure the same thing, and the
// field names are what makes that legible to a consumer without reading this
// file: approved_count and pending_count are counts of TRANSCRIPTS, while
// rejected_attempt_count and withdrawn_attempt_count are counts of SUBMISSION
// ATTEMPTS, because one transcript can be refused or withdrawn by one
// collective repeatedly and each occurrence is its own instance.
type contributedCollective struct {
	ID              pgtype.UUID `json:"id"`
	Name            string      `json:"name"`
	Description     pgtype.Text `json:"description"`
	LinkedGithubOrg pgtype.Text `json:"linked_github_org"`
	// ApprovedCount counts DISTINCT TRANSCRIPTS currently accepted.
	ApprovedCount int32 `json:"approved_count"`
	// PendingCount counts DISTINCT TRANSCRIPTS currently awaiting review.
	PendingCount int32 `json:"pending_count"`
	// RejectedAttemptCount counts REFUSAL EVENTS, not transcripts. Three
	// refusals of one transcript are three refusals; that is what makes a
	// repeatedly-refused submission legible instead of a bare zero.
	RejectedAttemptCount int32 `json:"rejected_attempt_count"`
	// WithdrawnAttemptCount counts WITHDRAWAL EVENTS, not transcripts: both
	// retractions by the owner and removals by the collective, added together.
	// Before this counter existed those events were counted nowhere, so a
	// contribution that ended in a withdrawal simply vanished from every total
	// and the person had no way to tell it had ever happened.
	WithdrawnAttemptCount int32 `json:"withdrawn_attempt_count"`
}

// ListMyCollectiveContributions returns the collectives the caller has offered
// transcripts to. GET /users/me/collectives/contributions (AuthRequired).
//
// It is owner-only BY ROUTE: the query takes the authenticated caller's id and
// there is deliberately no username parameter and no username variant, so the
// pending, refused and withdrawn counts - which are nobody else's business -
// have no route through which another viewer could ask for them.
//
// Collectives holding nothing but submissions still awaiting review ARE listed,
// with approved_count = 0. Being told nothing until something is accepted is
// how a person loses track of what they offered.
func (h *Handler) ListMyCollectiveContributions(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized,
			"Cannot list your contributed collectives: this request carries no signed-in identity, and contributions "+
				"are readable only by the person who made them. Sign in and retry.")
		return
	}

	rows, err := h.queries.ListOwnerCollectiveContributions(r.Context(), user.PgID())
	if err != nil {
		writeError(w, http.StatusInternalServerError,
			"Cannot list your contributed collectives: reading the contribution counters failed in the database while "+
				"aggregating your share history. Your contributions are unchanged and nothing was written. Retry; if it "+
				"keeps failing the village's database is unavailable and an operator has to look at it.")
		return
	}

	out := make([]contributedCollective, 0, len(rows))
	for _, row := range rows {
		out = append(out, contributedCollective{
			ID:                    row.ID,
			Name:                  row.Name,
			Description:           row.Description,
			LinkedGithubOrg:       row.LinkedGithubOrg,
			ApprovedCount:         row.ApprovedCount,
			PendingCount:          row.PendingCount,
			RejectedAttemptCount:  row.RejectedAttemptCount,
			WithdrawnAttemptCount: row.WithdrawnAttemptCount,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"collectives": out})
}

// transcriptCollective is the wire shape of one accepted membership of a
// transcript in a collective the viewer may see.
type transcriptCollective struct {
	ID              pgtype.UUID        `json:"id"`
	Name            string             `json:"name"`
	Description     pgtype.Text        `json:"description"`
	LinkedGithubOrg pgtype.Text        `json:"linked_github_org"`
	SharedAt        pgtype.Timestamptz `json:"shared_at"`
}

// ListTranscriptCollectives returns the collectives that hold this transcript
// and that the viewer may see. GET /transcripts/{id}/collectives (AuthOptional).
//
// Two gates apply inside the query, and both answer with an EMPTY LIST rather
// than a refusal: the collective visibility rule, and the transcript owner's
// contributor opt-in. A refusal would itself confirm that memberships exist and
// are being withheld, which is exactly what a person who has not opted in to
// being listed asked not to happen.
// transcriptCollectivesInvisible is one answer for "no such transcript" and "not
// yours to see", so asking cannot be used to discover which transcripts exist.
const transcriptCollectivesInvisible = "Cannot list this transcript's collectives: no transcript with that id is " +
	"visible to you. Either it does not exist, or it is not public and has not been shared with a collective you " +
	"belong to. Sign in as its owner, or ask the owner to share it, then retry."

func (h *Handler) ListTranscriptCollectives(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest,
			"Cannot list this transcript's collectives: the id in the path is not a UUID, so no transcript could be "+
				"looked up. Use the transcript's id as it appears in its URL.")
		return
	}

	transcript, err := h.queries.GetTranscriptByID(r.Context(), toPgUUID(id))
	user := GetUser(r.Context())
	// One answer for "no such transcript" and "not yours to see", so that asking
	// cannot be used to discover which transcripts exist.
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, transcriptCollectivesInvisible)
		} else {
			writeError(w, http.StatusInternalServerError, "Cannot read the transcript for its collective associations because the database lookup failed. No availability decision was made; retry the lookup.")
		}
		return
	}
	allowed, err := h.transcriptViewAccess(r.Context(), user, transcript)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot determine transcript access for its collective associations because a database grant lookup failed. No availability decision was made; retry the lookup.")
		return
	}
	if !allowed {
		writeError(w, http.StatusNotFound, transcriptCollectivesInvisible)
		return
	}

	rows, err := h.queries.ListTranscriptCollectivesForViewer(r.Context(), sqlc.ListTranscriptCollectivesForViewerParams{
		TranscriptID:  transcript.ID,
		UserID:        viewerID(user),
		ViewerIsOwner: user != nil && transcript.OwnerID == user.PgID(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError,
			"Cannot list this transcript's collectives: reading its memberships failed in the database. Nothing was "+
				"changed. Retry; if it keeps failing the village's database is unavailable and an operator has to look at it.")
		return
	}

	out := make([]transcriptCollective, 0, len(rows))
	for _, row := range rows {
		out = append(out, transcriptCollective{
			ID:              row.ID,
			Name:            row.Name,
			Description:     row.Description,
			LinkedGithubOrg: row.LinkedGithubOrg,
			SharedAt:        row.SharedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"collectives": out})
}

// viewerID is the caller's id for a visibility predicate, or the SQL NULL an
// anonymous viewer needs so the "or the viewer is a member" branch cannot match.
func viewerID(user *AuthUser) pgtype.UUID {
	if user == nil {
		return pgtype.UUID{}
	}
	return user.PgID()
}
