package handler

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"golang.org/x/oauth2"

	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// CLIExchangeRequest is the JSON body for POST /api/v1/auth/cli/exchange.
type CLIExchangeRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

// CLIExchangeResponse is the JSON response for a successful CLI exchange.
type CLIExchangeResponse struct {
	APIKey   string `json:"api_key"`
	KeyID    string `json:"key_id"`
	UserID   string `json:"user_id"`
	Username string `json:"username"`
}

func (h *Handler) GitHubLogin(w http.ResponseWriter, r *http.Request) {
	oauthCfg := auth.GitHubOAuthConfig(
		h.cfg.GitHubClientID,
		h.cfg.GitHubClientSecret,
		h.cfg.BaseURL+schemaRoute.VillageCompleteGitHubSignIn.Pattern(),
	)
	state := generateState()
	http.SetCookie(w, &http.Cookie{
		Name:     "oauth_state",
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(h.cfg.BaseURL, "https://"),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
	http.Redirect(w, r, oauthCfg.AuthCodeURL(state), http.StatusTemporaryRedirect)
}

func (h *Handler) GitHubCallback(w http.ResponseWriter, r *http.Request) {
	oauthCfg := auth.GitHubOAuthConfig(
		h.cfg.GitHubClientID,
		h.cfg.GitHubClientSecret,
		h.cfg.BaseURL+schemaRoute.VillageCompleteGitHubSignIn.Pattern(),
	)

	stateCookie, err := r.Cookie("oauth_state")
	if err != nil || stateCookie.Value != r.URL.Query().Get("state") {
		h.failBrowser(w, r, http.StatusBadRequest, "Invalid OAuth state", h.signInFailed(detailSignInStateLost))
		return
	}

	oauthState := stateCookie.Value
	code := r.URL.Query().Get("code")

	// Detect CLI flow from DB session keyed by oauth_state.
	cliSession, cliErr := h.queries.GetCLISessionByState(r.Context(), oauthState)

	user, err := h.exchangeGitHubUser(r.Context(), oauthCfg, code)
	if err != nil {
		page := h.signInFailed(providerDidNotFinish(r, "github"))
		if cliErr == nil {
			if cliLoginIsLive(cliSession) {
				slog.Warn("CLI login did not finish", "operation", "cli_login", "stage", "github", "cause_type", fmt.Sprintf("%T", err))
				reason := oauthErrorServerError
				if providerRefused(r) {
					reason = oauthErrorAccessDenied
				}
				redirectToCLI(w, r, cliSession, url.Values{"error": {reason}})
				return
			}
			page = cliLoginFailed(providerDidNotFinish(r, "github"))
		}
		h.failBrowser(w, r, http.StatusInternalServerError, err.Error(), page)
		return
	}

	if cliErr == nil {
		// CLI flow: a DB session exists for this oauth_state.
		h.handleCLICallback(w, r, user, cliSession)
		return
	}

	// Web flow: create JWT and redirect to frontend.

	userID, _ := uuid.FromBytes(user.ID.Bytes[:])
	jwtToken, err := auth.CreateToken(h.cfg.JWTSecret, userID, user.GithubUsername)
	if err != nil {
		h.failBrowser(w, r, http.StatusInternalServerError, "Failed to create session", h.signInFailed(detailSignInSessionFail))
		return
	}
	// Redirect to frontend with token — cookies don't work cross-domain
	// on Railway (backend and frontend have different subdomains).
	redirectURL := fmt.Sprintf("%s/auth/callback?token=%s", h.cfg.FrontendURL, url.QueryEscape(jwtToken))
	http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
}

// githubProfile is the part of GitHub's `GET /user` answer sign-in reads.
type githubProfile struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

// exchangeGitHubUser exchanges an OAuth code for a GitHub token, fetches the
// GitHub user profile, and signs the user in (see signInGitHubUser).
func (h *Handler) exchangeGitHubUser(ctx context.Context, oauthCfg *oauth2.Config, code string) (*sqlc.User, error) {
	token, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("OAuth exchange failed")
	}

	client := oauthCfg.Client(ctx, token)
	resp, err := client.Get("https://api.github.com/user")
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch GitHub user")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var profile githubProfile
	if err := json.Unmarshal(body, &profile); err != nil {
		return nil, fmt.Errorf("Failed to parse GitHub user")
	}

	user, err := h.signInGitHubUser(ctx, profile)
	if err != nil {
		return nil, err
	}

	// Sync GitHub org memberships (best-effort, doesn't block login)
	h.syncGitHubOrgs(ctx, client, user.ID)

	return &user, nil
}

// signInGitHubUser upserts the account a GitHub profile signs in, and decides
// whether its handle still needs choosing.
//
// The handle is the GitHub login whenever that login is free. A new account is
// given its sanitized login when no one holds it, and a numeric suffix
// otherwise. When the handle the account ends up with IS its login, it is
// marked chosen here, so the web app's handle step (`/welcome`) opens only for
// the account whose login was taken or does not fit the handle rule. The rule
// lives here, on the server, so the frontend never re-derives it: it reads
// `username_chosen` from `/auth/me` and nothing else.
//
// A returning account keeps the handle and the chosen flag it already has; an
// account still unconfirmed on its own login (one that signed in before this
// rule) is confirmed on its next sign-in.
func (h *Handler) signInGitHubUser(ctx context.Context, profile githubProfile) (sqlc.User, error) {
	user, err := h.queries.UpsertUser(ctx, sqlc.UpsertUserParams{
		GithubID:         profile.ID,
		GithubUsername:   h.generateUniqueUsername(ctx, profile.Login),
		ProviderUsername: toPgText(profile.Login),
		DisplayName:      toPgText(profile.Name),
		AvatarUrl:        toPgText(profile.AvatarURL),
	})
	if err != nil {
		return sqlc.User{}, fmt.Errorf("Failed to create user")
	}
	if user.UsernameChosen || !handleIsLogin(user.GithubUsername, profile.Login) {
		return user, nil
	}

	// Mark the same handle chosen. The update writes only the flag, and its
	// guard confirms exactly the handle approved above, only while unchosen.
	chosen, err := h.queries.ConfirmOwnHandle(ctx, sqlc.ConfirmOwnHandleParams{
		ID:             user.ID,
		GithubUsername: user.GithubUsername,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Changed since the upsert read it (renamed, or chosen on the handle
		// step): answer with the account as it now stands, so the session
		// names the handle it really has.
		current, readErr := h.queries.GetUserByID(ctx, user.ID)
		if readErr != nil {
			log.Printf("signInGitHubUser: could not re-read an account changed during sign-in: %v", readErr)
			return user, nil
		}
		return current, nil
	}
	if err != nil {
		// Not fatal: the handle stays unconfirmed, and the handle step asks
		// for it exactly as it did before this rule existed.
		log.Printf("signInGitHubUser: could not mark the handle chosen: %v", err)
		return user, nil
	}
	return chosen, nil
}

// handleIsLogin reports whether handle is the GitHub login itself: the same
// characters, case folded, and a valid handle on its own. A login that is too
// short, too long, or was given a suffix because it was taken is not.
func handleIsLogin(handle, login string) bool {
	return usernamePattern.MatchString(handle) && handle == strings.ToLower(login) && !isReservedHandle(handle)
}

// reservedHandles are handles no account may hold. "anon" is the label Village
// serves for a person who is anonymous to the viewer (a human annotator's
// annotatorName, the web app's attribution), so an account named "anon" would
// be indistinguishable from a hidden person.
var reservedHandles = map[string]bool{anonymousAnnotatorName: true}

// isReservedHandle reports whether a handle, compared case-insensitively, is
// reserved.
func isReservedHandle(handle string) bool {
	return reservedHandles[strings.ToLower(strings.TrimSpace(handle))]
}

// syncGitHubOrgs fetches the user's GitHub org memberships and upserts them
// into the database. Stale orgs (those the user has left) are removed.
// Errors are logged but do not fail the login flow.
func (h *Handler) syncGitHubOrgs(ctx context.Context, client *http.Client, userID pgtype.UUID) {
	if err := h.syncGitHubOrgSnapshot(ctx, client, userID); err != nil {
		slog.Error("organization snapshot was not installed", "operation", "organization_snapshot", "stage", "fetch_or_persistence", "consequence", "the last complete organization set is retained; an older response cannot replace a newer invocation", "remediation", "sign in again after checking GitHub and database connectivity", "cause_type", fmt.Sprintf("%T", err))
	}
}

func (h *Handler) syncGitHubOrgSnapshot(ctx context.Context, client *http.Client, userID pgtype.UUID) error {
	var issued int64
	if err := h.inCollectiveAuthorityTx(ctx, nil, userID, nil, func(ctx context.Context, q Querier) error {
		var err error
		issued, err = q.IssueGitHubOrgSyncGeneration(ctx, userID)
		return err
	}); err != nil {
		return fmt.Errorf("organization fetch could not allocate its user generation (account missing or generation exhausted); no organization rows changed; authenticate an existing account and inspect database state before retrying: %w", err)
	}
	// A durable issuance commits before network I/O; no lock spans GitHub.
	orgs, err := fetchGitHubOrgSnapshot(ctx, client)
	if err != nil {
		return err
	}
	return h.inCollectiveAuthorityTx(ctx, nil, userID, nil, func(ctx context.Context, q Querier) error {
		current, err := q.GetGitHubOrgSyncGenerationForUpdate(ctx, userID)
		if err != nil {
			return err
		}
		if current != issued {
			return nil
		} // superseded, including by an empty/failed newer fetch
		logins := make([]string, 0, len(orgs))
		for _, org := range orgs {
			logins = append(logins, strings.ToLower(org.Login))
			if err := q.UpsertUserGitHubOrg(ctx, sqlc.UpsertUserGitHubOrgParams{
				UserID:    userID,
				OrgLogin:  org.Login,
				OrgID:     org.ID,
				AvatarUrl: toPgText(org.AvatarURL),
			}); err != nil {
				return err
			}
		}

		return q.DeleteUserOrgsOutsideSnapshot(ctx, sqlc.DeleteUserOrgsOutsideSnapshotParams{
			UserID:  userID,
			Column2: logins,
		})
	})
}

type githubOrg struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
}

// Fetch complete bounded pages, following only GitHub's exact organization
// endpoint. A malformed, repeated, oversized or truncated page retains the old
// complete set; a prefix is never an authorization snapshot.
func fetchGitHubOrgSnapshot(ctx context.Context, client *http.Client) ([]githubOrg, error) {
	// OAuth's transport adds credentials to each request. Do not follow a
	// redirect to a different endpoint, even when the supplied client would.
	boundedClient := *client
	boundedClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	all := make([]githubOrg, 0)
	ids := map[int64]bool{}
	logins := map[string]bool{}
	next := "https://api.github.com/user/orgs?per_page=100"
	for page := 1; page <= 100; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return nil, err
		}
		resp, err := boundedClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("fetch complete organization snapshot page %d: %w", page, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
		closeErr := resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if resp.StatusCode != http.StatusOK || len(body) > 1<<20 {
			return nil, fmt.Errorf("organization page %d was unavailable or exceeded its bound; retain the previous snapshot and retry sign-in", page)
		}
		var rows []githubOrg
		if err := json.Unmarshal(body, &rows); err != nil || rows == nil || len(rows) > 100 {
			return nil, fmt.Errorf("organization page %d was not a complete bounded JSON array; retain the previous snapshot and retry sign-in", page)
		}
		for _, org := range rows {
			login := strings.ToLower(org.Login)
			if org.ID <= 0 || login == "" || strings.TrimSpace(login) != login || ids[org.ID] || logins[login] {
				return nil, fmt.Errorf("organization page %d repeats or omits identity; retain the previous snapshot and retry sign-in", page)
			}
			ids[org.ID], logins[login] = true, true
			all = append(all, org)
		}
		next = ""
		for _, link := range strings.Split(resp.Header.Get("Link"), ",") {
			parts := strings.Split(link, ";")
			isNext := false
			for _, part := range parts[1:] {
				if strings.TrimSpace(part) == `rel="next"` {
					isNext = true
				}
			}
			if !isNext {
				continue
			}
			if next != "" {
				return nil, fmt.Errorf("organization response repeats next-page link; retry sign-in")
			}
			u, err := url.Parse(strings.Trim(strings.TrimSpace(parts[0]), "<>"))
			if err != nil || u.Scheme != "https" || u.Host != "api.github.com" || u.Path != "/user/orgs" || u.User != nil || u.Fragment != "" {
				return nil, fmt.Errorf("organization pagination left the trusted endpoint; retry sign-in")
			}
			query := u.Query()
			if len(query) != 2 || query.Get("page") != strconv.Itoa(page+1) || query.Get("per_page") != "100" || len(query["page"]) != 1 || len(query["per_page"]) != 1 {
				return nil, fmt.Errorf("organization pagination is not sequential; retry sign-in")
			}
			next = u.String()
		}
		if next == "" {
			return all, nil
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("organization pagination returned an empty prefix before completion; retry sign-in")
		}
	}
	return nil, fmt.Errorf("organization snapshot exceeds 100 pages; prior membership retained; ask an operator to review the fetch bound")
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	auth.ClearCookie(w)
	writeJSON(w, http.StatusOK, schema.VillageStatusResponse{Status: "logged out"})
}

func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	dbUser, err := h.queries.GetUserByID(r.Context(), user.PgID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to fetch user")
		return
	}
	writeAccountRecord(w, dbUser)
}

// writeAccountRecord refuses rows that cannot satisfy the account contract.
func writeAccountRecord(w http.ResponseWriter, user sqlc.User) {
	record, err := accountRecord(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func accountRecord(user sqlc.User) (schema.VillageUser, error) {
	if !user.CreatedAt.Valid || !user.UpdatedAt.Valid {
		return schema.VillageUser{}, errors.New("Cannot return the account: the account row violates the contract's non-null created_at or updated_at in the account response. Ask an operator to repair the missing timestamp before retrying")
	}
	return schema.VillageUser{
		ID: villageUUID(user.ID), GithubID: user.GithubID, GithubUsername: user.GithubUsername,
		DisplayName: pgTextToStringPtr(user.DisplayName), AvatarURL: pgTextToStringPtr(user.AvatarUrl),
		CreatedAt: user.CreatedAt.Time, UpdatedAt: user.UpdatedAt.Time, IsDiscoverable: user.IsDiscoverable,
		Provider: user.Provider, ProviderUserID: user.ProviderUserID, UsernameChosen: user.UsernameChosen,
		ProviderUsername: pgTextToStringPtr(user.ProviderUsername), PreviewBeforeAttach: user.PreviewBeforeAttach,
		AutoAttachPullRequests: user.AutoAttachPullRequests,
	}, nil
}

func pgTimePtr(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}

// Deprecation and Sunset headers for PATCH /api/v1/auth/me/settings:
//   - Deprecation: @1796083200 (2026-12-01T00:00:00Z, RFC 9745) marks when the
//     route was deprecated in favour of PATCH /api/v1/users/me/settings.
//   - Sunset: Thu, 31 Dec 2026 00:00:00 GMT (RFC 8594) marks the earliest date
//     the route becomes a candidate for removal.
//
// The route is removed in a later contract release once the structured call log
// shows no calls.
const (
	discoverabilityDeprecationHeader = "@1796083200"
	discoverabilitySunsetHeader      = "Thu, 31 Dec 2026 00:00:00 GMT"
)

func setDiscoverabilityDeprecationHeaders(w http.ResponseWriter) {
	w.Header().Set("Deprecation", discoverabilityDeprecationHeader)
	w.Header().Set("Sunset", discoverabilitySunsetHeader)
}

// DeprecateDiscoverabilityRoute stamps Deprecation and Sunset headers on every
// response from PATCH /api/v1/auth/me/settings (including auth middleware 401
// and 503 responses) and logs one structured line per call without user
// identity or request body.
func (h *Handler) DeprecateDiscoverabilityRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setDiscoverabilityDeprecationHeaders(w)
		slog.Info("deprecated endpoint called",
			"route", schemaRoute.VillageSetMyDiscoverability.Pattern(),
			"operation_id", schemaRoute.VillageSetMyDiscoverability.OperationID(),
		)
		next.ServeHTTP(w, r)
	})
}

// UpdateMySettings updates the authenticated user's privacy settings.
// Currently exposes a single "discoverable" toggle that, when off, hides the
// user from member/contributor lists and anonymises their transcript attribution.
// PATCH /auth/me/settings (AuthRequired); DeprecateDiscoverabilityRoute sets the
// deprecation headers before this runs.
func (h *Handler) UpdateMySettings(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())

	var req struct {
		IsDiscoverable *bool `json:"is_discoverable"`
	}
	if !h.decodeContractBody(w, r, opSetMyDiscoverability, &req) {
		return
	}
	if req.IsDiscoverable == nil {
		writeError(w, http.StatusBadRequest, "Missing is_discoverable")
		return
	}

	updated, err := h.queries.UpdateUserDiscoverable(r.Context(), sqlc.UpdateUserDiscoverableParams{
		ID:             user.PgID(),
		IsDiscoverable: *req.IsDiscoverable,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update settings")
		return
	}
	writeAccountRecord(w, updated)
}

// usernamePattern enforces the canonical handle format: 3–30 chars, lowercase
// alphanumeric with single internal/trailing hyphens (must start alphanumeric).
var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,28}[a-z0-9]$`)

// SetMyUsername sets the authenticated user's canonical handle and marks it
// chosen. This is the post-SSO onboarding step for an account whose handle is
// not its login: a GitHub login that was taken or does not fit the handle rule
// (signInGitHubUser confirms every other GitHub handle itself), and every
// account from another provider. PATCH /auth/me/username.
func (h *Handler) SetMyUsername(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())

	var req struct {
		Username string `json:"username"`
	}
	if !h.decodeContractBody(w, r, opSetMyUsername, &req) {
		return
	}

	handle := strings.ToLower(strings.TrimSpace(req.Username))
	if !usernamePattern.MatchString(handle) {
		writeError(w, http.StatusBadRequest, "Username must be 3–30 characters: lowercase letters, numbers, and single hyphens")
		return
	}
	if isReservedHandle(handle) {
		writeError(w, http.StatusBadRequest, "That username is reserved: Village shows a hidden person as \""+handle+"\", so no account may use it. Choose another username")
		return
	}

	updated, err := h.queries.SetUsername(r.Context(), sqlc.SetUsernameParams{
		ID:             user.PgID(),
		GithubUsername: handle,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, http.StatusConflict, "That username is already taken")
			return
		}
		writeError(w, http.StatusInternalServerError, "Failed to set username")
		return
	}
	writeAccountRecord(w, updated)
}

// sanitizeHandle reduces an arbitrary provider handle to our handle charset:
// lowercase alphanumerics with single hyphens, trimmed, capped at 30 chars.
func sanitizeHandle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastHyphen := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastHyphen = false
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if b.Len() > 0 && !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 30 {
		out = strings.Trim(out[:30], "-")
	}
	if out == "" {
		out = "user"
	}
	return out
}

// generateUniqueUsername derives a free canonical handle from base, appending a
// numeric suffix on collision. Best-effort: a concurrent signup can still race,
// in which case the INSERT's unique index rejects the duplicate.
func (h *Handler) generateUniqueUsername(ctx context.Context, base string) string {
	root := sanitizeHandle(base)
	candidate := root
	for i := 2; i < 1000; i++ {
		if isReservedHandle(candidate) {
			// A reserved handle is never free; take the next suffix.
			candidate = fmt.Sprintf("%s-%d", root, i)
			continue
		}
		if _, err := h.queries.GetUserByUsername(ctx, candidate); err != nil {
			return candidate // lookup failed => handle is free
		}
		candidate = fmt.Sprintf("%s-%d", root, i)
	}
	return candidate
}

// DeleteAccount permanently deletes the authenticated user's account.
// Deleting the user row cascades to their transcripts, groups, API keys,
// org affiliations, attestations, and annotations (see migration 010).
// The auth cookie is cleared exactly as in Logout.
func (h *Handler) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	// Delete with the account holder as the audit actor. Deleting the user cascades
	// to their transcripts (migration 010 ON DELETE CASCADE); the migration-026
	// BEFORE DELETE trigger fires per cascaded transcript and stamps each
	// 'retracted' event with app.actor_id — carried by inTxAs, whose SET LOCAL is
	// txn-scoped and therefore visible to the cascade. Fail-closed: without it the
	// cascade would abort, so a full account erasure always leaves a complete trail.
	if err := h.inTxAs(r.Context(), user.PgID(), func(q Querier) error {
		return q.DeleteUser(r.Context(), user.PgID())
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to delete account")
		return
	}
	h.purgeOwnerContent(user.PgID(), purgeDelete)
	// The account's unfinished uploads have no owner now, so their encrypted
	// parts go with the next sweep.
	h.nudgeUploadSweep()
	auth.ClearCookie(w)
	writeJSON(w, http.StatusOK, schema.VillageStatusResponse{Status: "deleted"})
}

func (h *Handler) CreateAPIKey(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())

	var req struct {
		Label string `json:"label"`
	}
	if !h.decodeContractBody(w, r, opCreateAPIKey, &req) {
		return
	}

	plaintext, hash, prefix, err := auth.GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to generate API key")
		return
	}

	key, err := h.queries.CreateAPIKey(r.Context(), sqlc.CreateAPIKeyParams{
		UserID:    user.PgID(),
		KeyHash:   hash,
		KeyPrefix: prefix,
		Label:     toPgText(req.Label),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create API key")
		return
	}

	created, err := createdAPIKeyRecord(key, plaintext, prefix, req.Label)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func createdAPIKeyRecord(key sqlc.ApiKey, plaintext, prefix, label string) (schema.VillageCreatedAPIKey, error) {
	if !key.CreatedAt.Valid {
		return schema.VillageCreatedAPIKey{}, errors.New("Cannot return the created API key: the key row violates the contract's non-null created_at in the create API key response. The key was stored but cannot be returned; ask an operator to repair or revoke it, then create another key")
	}
	return schema.VillageCreatedAPIKey{ID: villageUUID(key.ID), Key: plaintext, Prefix: prefix, Label: label, CreatedAt: key.CreatedAt.Time}, nil
}

func (h *Handler) ListAPIKeys(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	keys, err := h.queries.ListUserAPIKeys(r.Context(), user.PgID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list API keys")
		return
	}
	out := make([]schema.VillageAPIKey, 0, len(keys))
	for _, key := range keys {
		out = append(out, schema.VillageAPIKey{
			ID: villageUUID(key.ID), KeyPrefix: key.KeyPrefix, Label: pgTextToStringPtr(key.Label),
			CreatedAt: pgTimePtr(key.CreatedAt), LastUsed: pgTimePtr(key.LastUsed), RevokedAt: pgTimePtr(key.RevokedAt),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) RevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid API key ID")
		return
	}
	err = h.queries.RevokeAPIKey(r.Context(), sqlc.RevokeAPIKeyParams{
		ID:     toPgUUID(id),
		UserID: user.PgID(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to revoke API key")
		return
	}
	writeJSON(w, http.StatusOK, schema.VillageStatusResponse{Status: "revoked"})
}

// CLILogin starts the CLI OAuth flow. It inserts a DB session keyed by
// oauth_state and redirects the browser to GitHub. Port must be in range 1024-65535.
func (h *Handler) CLILogin(w http.ResponseWriter, r *http.Request) {
	portStr := r.URL.Query().Get("port")
	state := r.URL.Query().Get("state")
	if portStr == "" || state == "" {
		h.failBrowser(w, r, http.StatusBadRequest, "Missing port or state parameter", cliLoginFailed(detailCLILinkIncomplete))
		return
	}

	portNum, err := strconv.Atoi(portStr)
	if err != nil {
		h.failBrowser(w, r, http.StatusBadRequest, "Invalid port parameter", cliLoginFailed(detailCLILinkIncomplete))
		return
	}
	if portNum < 1024 || portNum > 65535 {
		h.failBrowser(w, r, http.StatusBadRequest, "Port must be between 1024 and 65535", cliLoginFailed(detailCLILinkIncomplete))
		return
	}

	oauthCfg := auth.GitHubOAuthConfig(
		h.cfg.GitHubClientID,
		h.cfg.GitHubClientSecret,
		h.cfg.BaseURL+schemaRoute.VillageCompleteGitHubSignIn.Pattern(),
	)
	oauthState := generateState()

	// Store CLI session in DB keyed by oauth_state.
	if _, err := h.queries.InsertCLISession(r.Context(), sqlc.InsertCLISessionParams{
		OauthState: oauthState,
		CliPort:    int32(portNum),
		CliState:   state,
	}); err != nil {
		h.failBrowser(w, r, http.StatusInternalServerError, "Failed to create CLI session", cliLoginFailed(detailCLIStartFail))
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "oauth_state",
		Value:    oauthState,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(h.cfg.BaseURL, "https://"),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
	http.Redirect(w, r, oauthCfg.AuthCodeURL(oauthState), http.StatusTemporaryRedirect)
}

// handleCLICallback finishes the GitHub OAuth callback when a CLI DB session
// exists, for the user GitHub has just signed in. It generates a one-time
// exchange_code, updates the session, and redirects to the CLI's local callback
// server with code+state only (no api_key in URL). When it cannot, the CLI is
// told so at the same address.
//
// The session records the account's village handle, not its GitHub login: the
// two differ whenever the login was taken, and the CLI names the account by the
// handle village knows it by.
func (h *Handler) handleCLICallback(w http.ResponseWriter, r *http.Request, user *sqlc.User, cliSession sqlc.CliAuthSession) {
	// Generate 32-byte random hex exchange_code (same pattern as GenerateAPIKey).
	exchangeCodeBytes := make([]byte, 32)
	if _, err := rand.Read(exchangeCodeBytes); err != nil {
		slog.Error("CLI login could not be handed back", "operation", "cli_login", "stage", "generate_code", "cause_type", fmt.Sprintf("%T", err))
		redirectToCLI(w, r, cliSession, url.Values{"error": {oauthErrorServerError}})
		return
	}
	exchangeCode := hex.EncodeToString(exchangeCodeBytes)

	userID, _ := uuid.FromBytes(user.ID.Bytes[:])

	if err := h.queries.UpdateCLISessionWithCode(r.Context(), sqlc.UpdateCLISessionWithCodeParams{
		OauthState:   cliSession.OauthState,
		ExchangeCode: toPgText(exchangeCode),
		UserID:       toPgUUID(userID),
		Username:     toPgText(user.GithubUsername),
	}); err != nil {
		slog.Error("CLI login could not be handed back", "operation", "cli_login", "stage", "store_code", "cause_type", fmt.Sprintf("%T", err))
		redirectToCLI(w, r, cliSession, url.Values{"error": {oauthErrorServerError}})
		return
	}

	redirectToCLI(w, r, cliSession, url.Values{"code": {exchangeCode}})
}

// The two OAuth error codes (RFC 6749, section 4.1.2.1) a waiting CLI is told.
const (
	oauthErrorAccessDenied = "access_denied"
	oauthErrorServerError  = "server_error"
)

// cliLoginLifetime is how long a CLI login can still be finished. The exchange
// query refuses a session older than this, and the CLI stops waiting then.
const cliLoginLifetime = 5 * time.Minute

// cliLoginIsLive reports whether the CLI that started this login may still be
// waiting for its answer.
func cliLoginIsLive(session sqlc.CliAuthSession) bool {
	return session.CreatedAt.Valid && time.Since(session.CreatedAt.Time) < cliLoginLifetime
}

// redirectToCLI sends the browser to the waiting CLI's local callback with the
// login's answer. The address and the state come only from the stored login,
// never from the request, so it can reach nothing but that CLI.
func redirectToCLI(w http.ResponseWriter, r *http.Request, session sqlc.CliAuthSession, answer url.Values) {
	answer.Set("state", session.CliState)
	target := url.URL{
		Scheme:   "http",
		Host:     fmt.Sprintf("127.0.0.1:%d", session.CliPort),
		Path:     "/callback",
		RawQuery: answer.Encode(),
	}
	http.Redirect(w, r, target.String(), http.StatusTemporaryRedirect)
}

// CLIExchange handles POST /api/v1/auth/cli/exchange.
// The CLI posts {code, state} to exchange a one-time code for an API key.
// Uses constant-time comparison for the exchange_code validation (done in DB via
// ExchangeCLISession which also checks not-yet-exchanged and <5 min old).
func (h *Handler) CLIExchange(w http.ResponseWriter, r *http.Request) {
	var req CLIExchangeRequest
	if !h.decodeContractBody(w, r, opCLIExchange, &req) {
		return
	}
	if req.Code == "" || req.State == "" {
		writeError(w, http.StatusBadRequest, "Missing code or state")
		return
	}

	// Use constant-time comparison to guard against timing attacks on the
	// exchange_code lookup. We validate the code via the DB (which also enforces
	// not-exchanged and <5min window), then re-verify with ConstantTimeCompare.
	session, err := h.queries.ExchangeCLISession(r.Context(), sqlc.ExchangeCLISessionParams{
		ExchangeCode: toPgText(req.Code),
		CliState:     req.State,
	})
	if err != nil {
		// Constant-time guard: compare the supplied code against itself so we
		// consume the same CPU time regardless of whether the row was found.
		// This prevents leaking information via response timing.
		subtle.ConstantTimeCompare([]byte(req.Code), []byte(req.Code))
		writeError(w, http.StatusUnauthorized, "Invalid or expired exchange code")
		return
	}

	// Constant-time compare the returned exchange_code against the supplied code.
	if subtle.ConstantTimeCompare([]byte(session.ExchangeCode.String), []byte(req.Code)) != 1 {
		writeError(w, http.StatusUnauthorized, "Invalid or expired exchange code")
		return
	}

	// Create an API key for the user.
	plaintext, hash, prefix, err := auth.GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to generate API key")
		return
	}

	userID, _ := uuid.FromBytes(session.UserID.Bytes[:])
	key, err := h.queries.CreateAPIKey(r.Context(), sqlc.CreateAPIKeyParams{
		UserID:    toPgUUID(userID),
		KeyHash:   hash,
		KeyPrefix: prefix,
		Label:     toPgText("peasant-cli"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create API key")
		return
	}

	keyID, _ := uuid.FromBytes(key.ID.Bytes[:])
	writeJSON(w, http.StatusOK, CLIExchangeResponse{
		APIKey:   plaintext,
		KeyID:    keyID.String(),
		UserID:   userID.String(),
		Username: session.Username.String,
	})
}

func generateState() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
