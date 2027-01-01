package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// GitHubInstall starts the GitHub App install handshake for a collective. The
// caller must own the collective; it redirects them to GitHub's install page for
// the Village App with a signed state binding this handshake to them and to the
// collective, so the callback cannot be driven by anyone else.
// GET /api/v1/integrations/github/install (AuthRequired)
func (h *Handler) GitHubInstall(w http.ResponseWriter, r *http.Request) {
	if h.gh == nil || strings.TrimSpace(h.cfg.GitHubAppSlug) == "" {
		h.failBrowser(w, r, http.StatusNotImplemented, "GitHub App installation is not configured on this server", h.installFailed(detailInstallUnavailable))
		return
	}
	gid, err := uuid.Parse(strings.TrimSpace(r.URL.Query().Get("group_id")))
	if err != nil {
		h.failBrowser(w, r, http.StatusBadRequest, "group_id is required", h.installFailed(detailInstallNoCollective))
		return
	}
	groupID := pgtype.UUID{Bytes: gid, Valid: true}
	if !h.requireGroupOwner(w, r, groupID) {
		return
	}

	user := GetUser(r.Context())
	state, err := auth.CreateInstallState(h.cfg.JWTSecret, user.ID.String(), gid.String())
	if err != nil {
		h.failBrowser(w, r, http.StatusInternalServerError, "Could not start the GitHub App installation", h.installFailed(detailInstallTryAgain))
		return
	}

	target := "https://github.com/apps/" + url.PathEscape(strings.TrimSpace(h.cfg.GitHubAppSlug)) +
		"/installations/new?state=" + url.QueryEscape(state)
	http.Redirect(w, r, target, http.StatusFound)
}

// GitHubInstallCallback completes the install handshake: it reads the
// installation with the App's own credentials, records it, and returns the owner
// to the collective it was installed for.
//
// It does not trust the redirect's parameters alone. GitHub warns the
// installation_id can be spoofed and does not reliably forward the install URL's
// state to the setup URL, so the callback requires a session and reads the
// installation with the App JWT. The account is read from GitHub, never taken
// from the request, and it is recorded on a collective only when the caller's
// own account belongs to it, so a handshake reached by a link someone else sent
// cannot bind a collective to an installation its owner has no part in. The
// signed state, when present, selects which collective to bind; otherwise a
// collective already bound to the account, or the only owned collective with no
// org, is used.
//
// GET /api/v1/integrations/github/callback (AuthRequired)
func (h *Handler) GitHubInstallCallback(w http.ResponseWriter, r *http.Request) {
	if h.gh == nil {
		h.failBrowser(w, r, http.StatusNotImplemented, "GitHub App installation is not configured on this server", h.installFailed(detailInstallUnavailable))
		return
	}
	user := GetUser(r.Context())
	if user == nil {
		h.failBrowser(w, r, http.StatusUnauthorized, "Authentication required", h.installFailed(detailInstallSignedOut))
		return
	}

	installationID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("installation_id")), 10, 64)
	if err != nil || installationID <= 0 {
		h.failBrowser(w, r, http.StatusBadRequest, "installation_id is required", h.installFailed(detailInstallUnread))
		return
	}

	inst, err := h.gh.GetInstallation(r.Context(), installationID)
	if err != nil {
		h.failBrowser(w, r, http.StatusBadRequest, "Could not read the GitHub App installation", h.installFailed(detailInstallUnread))
		return
	}
	if err := h.queries.UpsertGitHubAppInstallation(r.Context(), sqlc.UpsertGitHubAppInstallationParams{
		InstallationID: inst.ID,
		AccountLogin:   inst.AccountLogin,
		AccountID:      inst.AccountID,
		AccountType:    pgtype.Text{String: inst.AccountType, Valid: inst.AccountType != ""},
	}); err != nil {
		h.failBrowser(w, r, http.StatusInternalServerError, "Could not record the GitHub App installation", h.installFailed(detailInstallTryAgain))
		return
	}

	// Target collective: an owned collective the caller may bind, chosen by the
	// rules below rather than by a field the owner had to set first.
	groups, err := h.queries.ListUserGroups(r.Context(), user.PgID())
	if err != nil {
		h.failBrowser(w, r, http.StatusInternalServerError, "Could not resolve the collective", h.installFailed(detailInstallTryAgain))
		return
	}
	preferred := ""
	if claims, err := auth.ValidateInstallState(h.cfg.JWTSecret, strings.TrimSpace(r.URL.Query().Get("state"))); err == nil && claims.UserID == user.ID.String() {
		preferred = claims.GroupID
	}

	// The linked org is a fact of the installation, so the callback records it
	// rather than requiring the owner to have set a matching field by hand
	// first. The signed state names the collective the handshake was started
	// from and is consulted first, because it is the owner's explicit choice.
	// Failing that, a collective already bound to this account is refreshed,
	// and failing that the only owned collective that carries no org yet. With
	// several unlinked collectives and no state, the account does not say which
	// one the owner meant, so nothing is bound and they are sent to their
	// collectives to start from the one they want.
	account := strings.TrimSpace(inst.AccountLogin)
	var bound *sqlc.ListUserGroupsRow
	if account != "" {
		if preferred != "" {
			for i := range groups {
				g := &groups[i]
				if schema.VillageCollectiveRole(g.Role) == schema.VillageCollectiveRoleOwner && uuid.UUID(g.ID.Bytes).String() == preferred {
					bound = g
					break
				}
			}
		}
		if bound == nil {
			for i := range groups {
				g := &groups[i]
				if schema.VillageCollectiveRole(g.Role) == schema.VillageCollectiveRoleOwner && g.LinkedGithubOrg.Valid && strings.EqualFold(strings.TrimSpace(g.LinkedGithubOrg.String), account) {
					bound = g
					break
				}
			}
		}
		if bound == nil {
			unlinked := make([]*sqlc.ListUserGroupsRow, 0, 1)
			for i := range groups {
				g := &groups[i]
				if schema.VillageCollectiveRole(g.Role) == schema.VillageCollectiveRoleOwner && !g.LinkedGithubOrg.Valid {
					unlinked = append(unlinked, g)
				}
			}
			if len(unlinked) == 1 {
				bound = unlinked[0]
			}
		}
	}

	target := ""
	if bound != nil {
		alreadyBound := bound.LinkedGithubOrg.Valid && strings.EqualFold(strings.TrimSpace(bound.LinkedGithubOrg.String), account)
		if !alreadyBound {
			// The account is read from GitHub, never from the request, but the
			// handshake can be reached by a link someone else sent. Recording
			// only an account the caller controls keeps such a link from binding
			// a collective to an installation its owner has no part in.
			identity, err := h.loadViewerIdentity(r.Context(), user)
			if err != nil {
				h.failBrowser(w, r, http.StatusInternalServerError, "Could not resolve the GitHub account", h.installFailed(detailInstallTryAgain))
				return
			}
			if !identity.controlsAccount(inst.AccountID) {
				bound = nil
			}
		}
		if bound != nil {
			target = uuid.UUID(bound.ID.Bytes).String()
			if !alreadyBound {
				if err := h.inCollectiveAuthorityTx(r.Context(), nil, user.PgID(), []pgtype.UUID{bound.ID}, func(ctx context.Context, q Querier) error {
					member, err := q.GetGroupMemberForShare(ctx, sqlc.GetGroupMemberForShareParams{GroupID: bound.ID, UserID: user.PgID()})
					if err != nil || schema.VillageCollectiveRole(member.Role) != schema.VillageCollectiveRoleOwner {
						return fmt.Errorf("collective installation binding refused because current ownership could not be verified; reload your collectives and retry")
					}
					identity, err := loadViewerIdentity(ctx, q, user)
					if err != nil {
						return err
					}
					if !identity.controlsAccount(inst.AccountID) {
						return fmt.Errorf("installation binding refused because current account control was lost; sign in again and retry from an organization you currently control")
					}
					return q.SetGroupLinkedGitHubOrg(ctx, sqlc.SetGroupLinkedGitHubOrgParams{
						ID:              bound.ID,
						LinkedGithubOrg: pgtype.Text{String: account, Valid: true},
					})
				}); err != nil {
					h.failBrowser(w, r, http.StatusInternalServerError, "Could not bind the collective to the installation", h.installFailed(detailInstallTryAgain))
					return
				}
			}
		}
	}

	frontend := strings.TrimRight(h.cfg.FrontendURL, "/")
	if target == "" {
		// Installed, but nothing was bound: the account may not be one the
		// caller controls, no owned collective may be an unambiguous choice, or
		// the binding may have been refused. The installation is recorded; send
		// the caller to their collectives.
		http.Redirect(w, r, frontend+"/groups?github_installed=1", http.StatusFound)
		return
	}
	http.Redirect(w, r, frontend+"/groups/"+target+"/settings?github_installed=1", http.StatusFound)
}
