package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/github"
)

// commitRefreshMaxPages bounds how many pages of commits a single refresh walks
// (100 commits/page), so even a large repo's refresh stays bounded.
const commitRefreshMaxPages = 5

// commitRefreshPerPage is the page size requested from GitHub (max allowed 100).
const commitRefreshPerPage = 100

// commitListLimit caps how many cached commits the list endpoint returns.
const commitListLimit = 200

// githubGuard returns the GitHub App client, or writes a 501 and returns false
// when the feature is not configured. Every collective-repo handler calls this
// first so the absent-config path is uniform and never panics.
func (h *Handler) githubGuard(w http.ResponseWriter) (*github.Client, bool) {
	if h.gh == nil {
		writeError(w, http.StatusNotImplemented, "GitHub repository linking is not configured on this server")
		return nil, false
	}
	return h.gh, true
}

// requireGroupOwner loads the caller's membership and rejects non-owners.
// Village's role model is owner | member | contributor | pending; "owner" is the
// admin role, so write operations (link/unlink/refresh) are gated to owners —
// matching every other owner-only mutation in groups.go.
func (h *Handler) requireGroupOwner(w http.ResponseWriter, r *http.Request, groupID pgtype.UUID) bool {
	user := GetUser(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "Authentication required")
		return false
	}
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: groupID,
		UserID:  user.PgID(),
	})
	if err != nil || schema.VillageCollectiveRole(member.Role) != schema.VillageCollectiveRoleOwner {
		writeError(w, http.StatusForbidden, "Collective owner access required")
		return false
	}
	return true
}

// linkRepoRequest is the body for POST /groups/{id}/repositories.
type linkRepoRequest struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
	// InstallationID is optional: when absent or non-positive, the installation
	// is resolved from the repository with the App's own credentials.
	InstallationID *int64 `json:"installation_id,omitempty"`
}

// repoResponse is the wire shape for a linked repository.
type repoResponse struct {
	ID             pgtype.UUID               `json:"id"`
	GroupID        pgtype.UUID               `json:"group_id"`
	Owner          string                    `json:"owner"`
	Name           string                    `json:"name"`
	InstallationID int64                     `json:"installation_id"`
	IsPrivate      bool                      `json:"is_private"`
	LinkedBy       schema.VillagePublicOwner `json:"linked_by"`
	LastSyncedAt   pgtype.Timestamptz        `json:"last_synced_at"`
	CreatedAt      pgtype.Timestamptz        `json:"created_at"`
}

// toRepoResponse projects one linked repository; linkedBy is the person who
// linked it as the viewer may see them (resolvePublicOwners).
func toRepoResponse(row sqlc.CollectiveRepository, linkedBy schema.VillagePublicOwner) repoResponse {
	return repoResponse{
		ID:             row.ID,
		GroupID:        row.GroupID,
		Owner:          row.Owner,
		Name:           row.Name,
		InstallationID: row.InstallationID,
		IsPrivate:      row.IsPrivate,
		LinkedBy:       linkedBy,
		LastSyncedAt:   row.LastSyncedAt,
		CreatedAt:      row.CreatedAt,
	}
}

// LinkRepository links a GitHub repository to a collective. Owner-only.
// The installation id is optional: when omitted it is resolved from the
// repository with the App's own credentials. Either way the App's access to the
// repo is validated (via GetRepository) before persisting, so a bad id or a repo
// the App was never granted produces a clean 400/404, not a dangling row.
// POST /groups/{id}/repositories (AuthRequired)
func (h *Handler) LinkRepository(w http.ResponseWriter, r *http.Request) {
	gh, ok := h.githubGuard(w)
	if !ok {
		return
	}
	groupID, ok := h.parseGroupID(w, r)
	if !ok {
		return
	}
	if !h.requireGroupOwner(w, r, groupID) {
		return
	}

	var req linkRepoRequest
	if !h.decodeContractBody(w, r, opLinkGroupRepository, &req) {
		return
	}
	req.Owner = strings.TrimSpace(req.Owner)
	req.Name = strings.TrimSpace(req.Name)
	if req.Owner == "" || req.Name == "" {
		writeError(w, http.StatusBadRequest, "owner and name are required")
		return
	}
	installationID := int64(0)
	if req.InstallationID != nil {
		installationID = *req.InstallationID
	}
	if installationID <= 0 {
		// Resolve the installation from the repository, so a caller that does
		// not know the id (a repository chosen from a picker) links without one.
		resolved, err := gh.GetRepositoryInstallation(r.Context(), req.Owner, req.Name)
		if err != nil {
			writeError(w, http.StatusBadRequest, "No GitHub App installation covers "+req.Owner+"/"+req.Name)
			return
		}
		installationID = resolved
	}

	// Validate access through the installation. This both proves the App can
	// reach the repo and tells us whether it's private.
	repo, err := gh.GetRepository(r.Context(), installationID, req.Owner, req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "The configured installation cannot access "+req.Owner+"/"+req.Name)
		return
	}

	// A collective may only link repositories that belong to the GitHub account
	// it is bound to. Without this, any collective owner could attach a repo the
	// App happens to be installed on under a different organization.
	group, err := h.queries.GetGroupByID(r.Context(), groupID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to read the collective")
		return
	}
	if group.LinkedGithubOrg.Valid && strings.TrimSpace(group.LinkedGithubOrg.String) != "" {
		installation, err := gh.GetInstallation(r.Context(), installationID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Could not read the GitHub App installation")
			return
		}
		if !strings.EqualFold(strings.TrimSpace(installation.AccountLogin), strings.TrimSpace(group.LinkedGithubOrg.String)) {
			writeError(w, http.StatusForbidden, "This collective can only link repositories from "+group.LinkedGithubOrg.String)
			return
		}
	}

	user := GetUser(r.Context())
	row, err := h.queries.LinkCollectiveRepository(r.Context(), sqlc.LinkCollectiveRepositoryParams{
		GroupID:        groupID,
		Owner:          repo.Owner,
		Name:           repo.Name,
		InstallationID: installationID,
		IsPrivate:      repo.Private,
		LinkedBy:       user.PgID(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to link repository")
		return
	}

	linkedBy, err := h.resolvePublicOwner(r.Context(), user, row.LinkedBy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "The repository was linked, but who linked it could not be shown; reload the collective's repositories")
		return
	}
	writeJSON(w, http.StatusCreated, toRepoResponse(row, linkedBy))
}

// UnlinkRepository removes a repository link from a collective. Owner-only.
// DELETE /groups/{id}/repositories/{owner}/{name} (AuthRequired)
func (h *Handler) UnlinkRepository(w http.ResponseWriter, r *http.Request) {
	groupID, ok := h.parseGroupID(w, r)
	if !ok {
		return
	}
	if !h.requireGroupOwner(w, r, groupID) {
		return
	}

	owner := strings.TrimSpace(chi.URLParam(r, "owner"))
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if owner == "" || name == "" {
		writeError(w, http.StatusBadRequest, "owner and name are required")
		return
	}

	affected, err := h.queries.UnlinkCollectiveRepository(r.Context(), sqlc.UnlinkCollectiveRepositoryParams{
		GroupID: groupID,
		Lower:   owner,
		Lower_2: name,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to unlink repository")
		return
	}
	if affected == 0 {
		writeError(w, http.StatusNotFound, "Repository is not linked to this collective")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "unlinked"})
}

// collectiveReadSettingUnknown is the refusal of a repository read when the
// collective's stored read setting is outside its set. Only an owner reads
// then, so the owner can repair the setting.
const collectiveReadSettingUnknown = "The read setting of this collective holds a value that this server does not know, so nothing was listed. An owner of the collective must set \"who can read\" again."

// admitRepositoryReader answers whether the caller may read the collective's
// repositories: the read_repositories row of the collective policy
// (collectiveaccess.ReadRepositories). A caller with no row, or with only a
// join request, gets 403 "Collective membership required". A member of a
// collective whose read setting is outside its set gets 403 with
// collectiveReadSettingUnknown. A failed read of either row, other than a
// missing row, answers 500. It writes the refusal and returns false.
func (h *Handler) admitRepositoryReader(w http.ResponseWriter, r *http.Request, user *AuthUser, groupID pgtype.UUID) bool {
	member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
		GroupID: groupID,
		UserID:  user.PgID(),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusForbidden, "Collective membership required")
			return false
		}
		writeError(w, http.StatusInternalServerError, "Failed to read your membership of this collective; nothing was listed. Retry the request.")
		return false
	}
	group, err := h.queries.GetGroupByID(r.Context(), groupID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusForbidden, "Collective membership required")
			return false
		}
		writeError(w, http.StatusInternalServerError, "Failed to read the collective's read setting; nothing was listed. Retry the request.")
		return false
	}
	decision := collectiveaccess.Allows(collectiveaccess.ReadRepositories(collectivePrincipalOf(user, &member), collectiveOf(group.DataAccess)))
	if decision.Allowed {
		return true
	}
	if decision.Refusal == collectiveaccess.RefusalUnknownSetting {
		writeError(w, http.StatusForbidden, collectiveReadSettingUnknown)
		return false
	}
	writeError(w, http.StatusForbidden, "Collective membership required")
	return false
}

// ListRepositories returns a collective's linked repositories. Readable by a
// caller whom the read_repositories row allows (see admitRepositoryReader).
// GET /groups/{id}/repositories (AuthRequired)
func (h *Handler) ListRepositories(w http.ResponseWriter, r *http.Request) {
	groupID, ok := h.parseGroupID(w, r)
	if !ok {
		return
	}

	// A caller whom the read_repositories row allows may list; everyone else
	// gets 403. What a member sees is then filtered to the accounts their own
	// GitHub account controls, because the repositories come from an
	// installation that belongs to an organisation or a person rather than to
	// the collective.
	user := GetUser(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	if !h.admitRepositoryReader(w, r, user, groupID) {
		return
	}

	rows, err := h.queries.ListCollectiveRepositories(r.Context(), groupID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list repositories")
		return
	}
	// Membership of the collective alone must not carry an organisation's
	// repository names to someone the organisation never included, so a row is
	// shown only when the viewer controls the account it comes from.
	identity, err := h.loadViewerIdentity(r.Context(), user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the viewer's GitHub account")
		return
	}
	allowed := h.allowedRepositoryInstallations(r.Context(), identity, rows)
	linkers := make([]pgtype.UUID, 0, len(rows))
	for _, row := range rows {
		linkers = append(linkers, row.LinkedBy)
	}
	people, err := h.resolvePublicOwners(r.Context(), user, linkers)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve who linked the collective's repositories")
		return
	}
	out := make([]repoResponse, 0, len(rows))
	for _, row := range rows {
		if !allowed[row.InstallationID] {
			continue
		}
		out = append(out, toRepoResponse(row, people.of(row.LinkedBy)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": out})
}

// commitResponse is the wire shape for a cached repository commit.
type commitResponse struct {
	SHA         string             `json:"sha"`
	Message     pgtype.Text        `json:"message"`
	AuthorName  pgtype.Text        `json:"author_name"`
	AuthorEmail pgtype.Text        `json:"author_email"`
	AuthoredAt  pgtype.Timestamptz `json:"authored_at"`
	CommittedAt pgtype.Timestamptz `json:"committed_at"`
}

// ListRepositoryCommits returns a linked repo's commits. It is cache-first:
// it serves the cached rows unless ?refresh=true is passed (owner-only), in
// which case it fetches from GitHub using a conditional request (the stored
// ETag) and only re-writes the cache when GitHub reports changes.
// GET /groups/{id}/repositories/{owner}/{name}/commits (AuthRequired)
func (h *Handler) ListRepositoryCommits(w http.ResponseWriter, r *http.Request) {
	groupID, ok := h.parseGroupID(w, r)
	if !ok {
		return
	}

	owner := strings.TrimSpace(chi.URLParam(r, "owner"))
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if owner == "" || name == "" {
		writeError(w, http.StatusBadRequest, "owner and name are required")
		return
	}

	user := GetUser(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	// Membership is checked before the link is read, so a caller who is not in
	// the collective cannot tell a linked repository from an unlinked one.
	if !h.admitRepositoryReader(w, r, user, groupID) {
		return
	}

	// The repo must be linked to this collective.
	repo, err := h.queries.GetCollectiveRepository(r.Context(), sqlc.GetCollectiveRepositoryParams{
		GroupID: groupID,
		Lower:   owner,
		Lower_2: name,
	})
	if err != nil {
		writeError(w, http.StatusNotFound, "Repository is not linked to this collective")
		return
	}

	// The repository is reached through an installation that belongs to an
	// organisation or a person, not to the collective, so a viewer must control
	// that account. Membership of the collective alone must not carry the
	// organisation's commit metadata to someone it never included, and the
	// answer is the one an unlinked repository gets: whether it is linked is not
	// theirs to learn.
	installation, err := h.queries.GetGitHubAppInstallation(r.Context(), repo.InstallationID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Repository is not linked to this collective")
		return
	}
	identity, err := h.loadViewerIdentity(r.Context(), user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to resolve the viewer's GitHub account")
		return
	}
	if !identity.controlsAccount(installation.AccountID) {
		writeError(w, http.StatusNotFound, "Repository is not linked to this collective")
		return
	}

	refresh := r.URL.Query().Get("refresh") == "true"
	refreshed := false
	if refresh {
		// Refresh is a mutation of cached data; gate it to owners.
		member, err := h.queries.GetGroupMember(r.Context(), sqlc.GetGroupMemberParams{
			GroupID: groupID,
			UserID:  user.PgID(),
		})
		if err != nil || schema.VillageCollectiveRole(member.Role) != schema.VillageCollectiveRoleOwner {
			writeError(w, http.StatusForbidden, "Collective owner access required to refresh commits")
			return
		}
		gh, ok := h.githubGuard(w)
		if !ok {
			return
		}
		if err := h.refreshRepositoryCommits(r, gh, repo); err != nil {
			writeError(w, http.StatusBadGateway, "Failed to fetch commits from GitHub: "+err.Error())
			return
		}
		refreshed = true
	}

	rows, err := h.queries.ListRepositoryCommits(r.Context(), sqlc.ListRepositoryCommitsParams{
		Lower:   repo.Owner,
		Lower_2: repo.Name,
		Limit:   commitListLimit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to read cached commits")
		return
	}

	out := make([]commitResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, commitResponse{
			SHA:         row.Sha,
			Message:     row.Message,
			AuthorName:  row.AuthorName,
			AuthorEmail: row.AuthorEmail,
			AuthoredAt:  row.AuthoredAt,
			CommittedAt: row.CommittedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"owner":        repo.Owner,
		"name":         repo.Name,
		"refreshed":    refreshed,
		"last_synced":  repo.LastSyncedAt,
		"commit_count": len(out),
		"commits":      out,
	})
}

// refreshRepositoryCommits fetches commits from GitHub for the linked repo using
// a conditional request keyed on the stored ETag, upserts any returned commits
// into the cache, and records the new ETag + sync time. When GitHub returns 304
// Not Modified, no rows are written and only the sync time is implied unchanged.
func (h *Handler) refreshRepositoryCommits(r *http.Request, gh *github.Client, repo sqlc.CollectiveRepository) error {
	etag := ""
	if repo.CommitsEtag.Valid {
		etag = repo.CommitsEtag.String
	}

	res, err := gh.ListCommits(r.Context(), repo.InstallationID, repo.Owner, repo.Name, github.ListCommitsOptions{
		PerPage:  commitRefreshPerPage,
		MaxPages: commitRefreshMaxPages,
		ETag:     etag,
	})
	if err != nil {
		return err
	}

	// 304: cache is current. Nothing to write.
	if res.NotModified {
		return nil
	}

	for _, c := range res.Commits {
		if c.SHA == "" {
			continue
		}
		if err := h.queries.UpsertRepositoryCommit(r.Context(), sqlc.UpsertRepositoryCommitParams{
			Owner:       repo.Owner,
			Name:        repo.Name,
			Sha:         c.SHA,
			Message:     toPgText(c.Message),
			AuthorName:  toPgText(c.AuthorName),
			AuthorEmail: toPgText(c.AuthorEmail),
			AuthoredAt:  timeToPg(c.AuthoredAt),
			CommittedAt: timeToPg(c.CommittedAt),
		}); err != nil {
			return err
		}
	}

	// Persist the new ETag so the next refresh can short-circuit on 304.
	if err := h.queries.UpdateCollectiveRepositorySync(r.Context(), sqlc.UpdateCollectiveRepositorySyncParams{
		GroupID:     repo.GroupID,
		Lower:       repo.Owner,
		Lower_2:     repo.Name,
		CommitsEtag: toPgText(res.ETag),
	}); err != nil {
		return err
	}
	return nil
}

// timeToPg converts a time.Time into pgtype.Timestamptz, treating the zero time
// as SQL NULL.
func timeToPg(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{Valid: false}
	}
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// parseGroupID parses the {id} path param as a group UUID.
func (h *Handler) parseGroupID(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid group ID")
		return pgtype.UUID{}, false
	}
	return toPgUUID(id), true
}

// allowedRepositoryInstallations reports, per installation, whether the viewer's
// account controls the account it belongs to.
//
// A collective's repositories are reached through a GitHub App installation, and
// that installation belongs to an organisation or a person rather than to the
// collective. Membership of the collective alone must not carry an
// organisation's repository names or commit metadata to someone the organisation
// never included, so a viewer must control the account their collective's
// repositories come from. A link whose installation cannot be read is denied
// rather than failing the whole list: that row is not the viewer's to see, and
// the others still are.
func (h *Handler) allowedRepositoryInstallations(ctx context.Context, identity *viewerIdentity, rows []sqlc.CollectiveRepository) map[int64]bool {
	allowed := make(map[int64]bool, len(rows))
	for _, row := range rows {
		if _, seen := allowed[row.InstallationID]; seen {
			continue
		}
		installation, err := h.queries.GetGitHubAppInstallation(ctx, row.InstallationID)
		if err != nil {
			allowed[row.InstallationID] = false
			continue
		}
		allowed[row.InstallationID] = identity.controlsAccount(installation.AccountID)
	}
	return allowed
}
