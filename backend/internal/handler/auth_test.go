package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/projectname"
	"github.com/peasant-labs/village/backend/internal/scanner"
	"github.com/peasant-labs/village/backend/internal/storage"
)

// ----------------------------------------------------------------------------
// mockQuerier — a zero-value stub that panics on any call not overridden.
// Tests embed it and override only the methods they exercise.
// ----------------------------------------------------------------------------

type mockQuerier struct {
	issueGitHubOrgSyncGeneration        func(context.Context, pgtype.UUID) (int64, error)
	getGitHubOrgSyncGenerationForUpdate func(context.Context, pgtype.UUID) (int64, error)
	deleteUserOrgsOutsideSnapshot       func(context.Context, sqlc.DeleteUserOrgsOutsideSnapshotParams) error
	// CLI session stubs
	insertCLISession         func(ctx context.Context, arg sqlc.InsertCLISessionParams) (pgtype.UUID, error)
	getCLISessionByState     func(ctx context.Context, oauthState string) (sqlc.CliAuthSession, error)
	updateCLISessionWithCode func(ctx context.Context, arg sqlc.UpdateCLISessionWithCodeParams) error
	exchangeCLISession       func(ctx context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error)

	listAttachmentsBindingTranscript func(context.Context, pgtype.UUID) ([]sqlc.PullRequestAttachment, error)

	// User stubs
	upsertUser                   func(ctx context.Context, arg sqlc.UpsertUserParams) (sqlc.User, error)
	upsertUserByProvider         func(ctx context.Context, arg sqlc.UpsertUserByProviderParams) (sqlc.User, error)
	getUserByID                  func(ctx context.Context, id pgtype.UUID) (sqlc.User, error)
	listPublicOwnersForViewer    func(ctx context.Context, arg sqlc.ListPublicOwnersForViewerParams) ([]sqlc.ListPublicOwnersForViewerRow, error)
	getUserByProviderIdentity    func(ctx context.Context, arg sqlc.GetUserByProviderIdentityParams) (sqlc.User, error)
	getUserByUsername            func(ctx context.Context, githubUsername string) (sqlc.User, error)
	getUserVisibleOrgsByUsername func(ctx context.Context, githubUsername string) ([]sqlc.GetUserVisibleOrgsByUsernameRow, error)
	listUserAllOrgs              func(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserAllOrgsRow, error)
	setUsername                  func(ctx context.Context, arg sqlc.SetUsernameParams) (sqlc.User, error)
	confirmOwnHandle             func(ctx context.Context, arg sqlc.ConfirmOwnHandleParams) (sqlc.User, error)
	deleteUser                   func(ctx context.Context, id pgtype.UUID) error

	// API key stubs
	createAPIKey        func(ctx context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error)
	getAPIKeyByHash     func(ctx context.Context, keyHash string) (sqlc.GetAPIKeyByHashRow, error)
	listUserAPIKeys     func(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserAPIKeysRow, error)
	revokeAPIKey        func(ctx context.Context, arg sqlc.RevokeAPIKeyParams) error
	touchAPIKeyLastUsed func(ctx context.Context, id pgtype.UUID) error

	// Whole-project contribution stubs
	hasUserVisibleOrg                 func(ctx context.Context, arg sqlc.HasUserVisibleOrgParams) (bool, error)
	listUserVisibleOrgs               func(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserVisibleOrgsRow, error)
	listLiveShareAttemptsForGroup     func(ctx context.Context, arg sqlc.ListLiveShareAttemptsForGroupParams) ([]sqlc.ListLiveShareAttemptsForGroupRow, error)
	listOwnerProjectShareCandidates   func(ctx context.Context, arg sqlc.ListOwnerProjectShareCandidatesParams) ([]sqlc.ListOwnerProjectShareCandidatesRow, error)
	listOwnerContributableTranscripts func(ctx context.Context, arg sqlc.ListOwnerContributableTranscriptsParams) ([]sqlc.ListOwnerContributableTranscriptsRow, error)

	// Transcript stubs
	getTranscriptIDByOwnerAndLocalID                                   func(ctx context.Context, arg sqlc.GetTranscriptIDByOwnerAndLocalIDParams) (pgtype.UUID, error)
	updateTranscriptMetadata                                           func(ctx context.Context, arg sqlc.UpdateTranscriptMetadataParams) (sqlc.Transcript, error)
	createTranscript                                                   func(ctx context.Context, arg sqlc.CreateTranscriptParams) (sqlc.Transcript, error)
	updateTranscriptByOwnerAndLocalID                                  func(ctx context.Context, arg sqlc.UpdateTranscriptByOwnerAndLocalIDParams) (sqlc.Transcript, error)
	getTranscriptByID                                                  func(ctx context.Context, id pgtype.UUID) (sqlc.Transcript, error)
	getTranscriptGovernanceForUpdate                                   func(ctx context.Context, id pgtype.UUID) (sqlc.GetTranscriptGovernanceForUpdateRow, error)
	listTranscriptAssociationsByOwnerAndIDs                            func(ctx context.Context, arg sqlc.ListTranscriptAssociationsByOwnerAndIDsParams) ([]sqlc.TranscriptAssociation, error)
	listTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashes func(ctx context.Context, arg sqlc.ListTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashesParams) ([]sqlc.TranscriptAssociation, error)
	insertTranscriptAssociations                                       func(ctx context.Context, arg sqlc.InsertTranscriptAssociationsParams) error
	listTranscriptAssociationIDsByOwner                                func(ctx context.Context, arg sqlc.ListTranscriptAssociationIDsByOwnerParams) ([]string, error)

	// Pull data stubs
	setTranscriptContentHash               func(ctx context.Context, arg sqlc.SetTranscriptContentHashParams) error
	setAcceptedRequestOperationFingerprint func(ctx context.Context, arg sqlc.SetAcceptedRequestOperationFingerprintParams) error
	listTranscriptAssociationsByTranscript func(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.TranscriptAssociation, error)
	getOrCreateTag                         func(ctx context.Context, name string) (sqlc.Tag, error)
	getTranscriptTags                      func(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.Tag, error)
	linkTranscriptTag                      func(ctx context.Context, arg sqlc.LinkTranscriptTagParams) error
	unlinkTranscriptTags                   func(ctx context.Context, transcriptID pgtype.UUID) error
	listTags                               func(ctx context.Context) ([]sqlc.ListTagsRow, error)
	listPopularTags                        func(ctx context.Context, limit int32) ([]sqlc.ListPopularTagsRow, error)
	listAllGroups                          func(ctx context.Context) ([]sqlc.ListAllGroupsRow, error)
	getTranscriptContentHash               func(ctx context.Context, id pgtype.UUID) (pgtype.Text, error)
	listPullableTranscripts                func(ctx context.Context, arg sqlc.ListPullableTranscriptsParams) ([]sqlc.ListPullableTranscriptsRow, error)
	listPullableTranscriptsInCollective    func(ctx context.Context, arg sqlc.ListPullableTranscriptsInCollectiveParams) ([]sqlc.ListPullableTranscriptsInCollectiveRow, error)
	listPullableTranscriptsByIDs           func(ctx context.Context, arg sqlc.ListPullableTranscriptsByIDsParams) ([]sqlc.ListPullableTranscriptsByIDsRow, error)
	countPullableTranscripts               func(ctx context.Context, userID pgtype.UUID) (int64, error)
	countPullableTranscriptsInCollective   func(ctx context.Context, arg sqlc.CountPullableTranscriptsInCollectiveParams) (int64, error)
	countTranscriptAnnotations             func(ctx context.Context, transcriptID pgtype.UUID) (int64, error)
	compareAndSwapTranscriptBlob           func(ctx context.Context, arg sqlc.CompareAndSwapTranscriptBlobParams) (sqlc.Transcript, error)
	setTranscriptPublishMetadataObject     func(ctx context.Context, arg sqlc.SetTranscriptPublishMetadataObjectParams) error
	replaceTranscriptPublishMetadataObject func(ctx context.Context, arg sqlc.ReplaceTranscriptPublishMetadataObjectParams) (int64, error)
	recordTranscriptContentRewrite         func(ctx context.Context, arg sqlc.RecordTranscriptContentRewriteParams) error
	insertIntegrityResult                  func(ctx context.Context, arg sqlc.InsertIntegrityResultParams) error
	servedIntegrityForContent              func(ctx context.Context, arg sqlc.ServedIntegrityForContentParams) (sqlc.ServedIntegrityForContentRow, error)
	hasOpenIntegrityFlag                   func(ctx context.Context, transcriptID pgtype.UUID) (bool, error)
	recordIntegrityTombstone               func(ctx context.Context, transcriptID pgtype.UUID) error
	inheritIntegrityTombstone              func(ctx context.Context, arg sqlc.InheritIntegrityTombstoneParams) error
	listIntegrityCandidates                func(ctx context.Context, arg sqlc.ListIntegrityCandidatesParams) ([]sqlc.Transcript, error)
	isInIntegrityCheckedSet                func(ctx context.Context, id pgtype.UUID) (bool, error)
	claimIntegrityAttempt                  func(ctx context.Context, arg sqlc.ClaimIntegrityAttemptParams) (int32, error)
	completeIntegrityAttempt               func(ctx context.Context, arg sqlc.CompleteIntegrityAttemptParams) error
	listOwnedSubagentTranscripts           func(ctx context.Context, arg sqlc.ListOwnedSubagentTranscriptsParams) ([]sqlc.ListOwnedSubagentTranscriptsRow, error)
	deleteTranscriptReturningDescriptor    func(ctx context.Context, id pgtype.UUID) (sqlc.DeleteTranscriptReturningDescriptorRow, error)
	listApprovedTranscriptShareGroups      func(ctx context.Context, transcriptID pgtype.UUID) ([]pgtype.UUID, error)

	// Project identity stubs. listOwnerProjectIdentities also counts its calls,
	// so a test can prove a page of transcripts resolves its project names in ONE
	// statement rather than one per row.
	listOwnerProjectIdentities      func(ctx context.Context, arg sqlc.ListOwnerProjectIdentitiesParams) ([]sqlc.ListOwnerProjectIdentitiesRow, error)
	listOwnerProjectIdentitiesCalls int
	countOwnerTranscriptsInProject  func(ctx context.Context, arg sqlc.CountOwnerTranscriptsInProjectParams) (int64, error)
	listProjectTranscriptsForViewer func(ctx context.Context, arg sqlc.ListProjectTranscriptsForViewerParams) ([]sqlc.Transcript, error)
	upsertOwnerOverride             func(ctx context.Context, arg sqlc.UpsertOwnerOverrideParams) (sqlc.OwnerOverride, error)
	deleteOwnerOverride             func(ctx context.Context, arg sqlc.DeleteOwnerOverrideParams) (int64, error)
	getOwnerOverride                func(ctx context.Context, arg sqlc.GetOwnerOverrideParams) (sqlc.OwnerOverride, error)

	// Transcript commit stubs
	insertTranscriptCommits             func(ctx context.Context, arg sqlc.InsertTranscriptCommitsParams) error
	deleteTranscriptCommits             func(ctx context.Context, transcriptID pgtype.UUID) error
	listTranscriptCommits               func(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.TranscriptCommit, error)
	listTranscriptCommitsForTranscripts func(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.TranscriptCommit, error)

	// Annotation stubs
	listAnnotationsByTranscriptID             func(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.Annotation, error)
	createManualAnnotation                    func(ctx context.Context, arg sqlc.CreateManualAnnotationParams) (sqlc.Annotation, error)
	bulkUpsertAnnotations                     func(ctx context.Context, arg sqlc.BulkUpsertAnnotationsParams) ([]sqlc.BulkUpsertAnnotationsRow, error)
	listAnnotationContentHashesByOwner        func(ctx context.Context, ownerID pgtype.UUID) ([]string, error)
	listOwnerAnnotationHashesForTranscriptIDs func(ctx context.Context, arg sqlc.ListOwnerAnnotationHashesForTranscriptIDsParams) ([]sqlc.ListOwnerAnnotationHashesForTranscriptIDsRow, error)
	deleteAnnotationByContentHash             func(ctx context.Context, arg sqlc.DeleteAnnotationByContentHashParams) error

	// Group membership stub (used for owner/admin gating)
	getGroupMember func(ctx context.Context, arg sqlc.GetGroupMemberParams) (sqlc.GroupMember, error)
	// getGroupByID stubs the collective read (used by the repository-link
	// organization guard). Unset returns a zero collective with no linked org.
	getGroupByID func(ctx context.Context, id pgtype.UUID) (sqlc.Group, error)
	// listUserGroups stubs the caller's collectives (used by the install
	// callback to find the one bound to the installation's account).
	listUserGroups         func(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserGroupsRow, error)
	listVisibleGroups      func(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListVisibleGroupsRow, error)
	updateUserDiscoverable func(ctx context.Context, arg sqlc.UpdateUserDiscoverableParams) (sqlc.User, error)

	// Collectives stubs. They are overridable func fields (rather than the
	// constant-nil shorthand used by the older group stubs) so a test can count
	// how many times a surface reaches the database and prove one aggregate
	// answers a whole page instead of one query per collective.
	listOwnerCollectiveContributions   func(ctx context.Context, ownerID pgtype.UUID) ([]sqlc.ListOwnerCollectiveContributionsRow, error)
	listOwnerCollectiveSubmissions     func(ctx context.Context, arg sqlc.ListOwnerCollectiveSubmissionsParams) ([]sqlc.ListOwnerCollectiveSubmissionsRow, error)
	listProjectCollectiveRollup        func(ctx context.Context, arg sqlc.ListProjectCollectiveRollupParams) ([]sqlc.ListProjectCollectiveRollupRow, error)
	listTranscriptCollectivesForViewer func(ctx context.Context, arg sqlc.ListTranscriptCollectivesForViewerParams) ([]sqlc.ListTranscriptCollectivesForViewerRow, error)

	// Selection write stubs. Unset, the share-state read panics and the ledger
	// insert succeeds, as before they were overridable.
	listOwnerSelectionShareStates func(ctx context.Context, arg sqlc.ListOwnerSelectionShareStatesParams) ([]sqlc.ListOwnerSelectionShareStatesRow, error)
	shareTranscriptWithStatus     func(ctx context.Context, arg sqlc.ShareTranscriptWithStatusParams) error

	// Collective repository / GitHub App stubs
	setGroupLinkedGitHubOrg        func(ctx context.Context, arg sqlc.SetGroupLinkedGitHubOrgParams) error
	upsertGitHubAppInstallation    func(ctx context.Context, arg sqlc.UpsertGitHubAppInstallationParams) error
	getGitHubAppInstallation       func(ctx context.Context, installationID int64) (sqlc.GithubAppInstallation, error)
	linkCollectiveRepository       func(ctx context.Context, arg sqlc.LinkCollectiveRepositoryParams) (sqlc.CollectiveRepository, error)
	unlinkCollectiveRepository     func(ctx context.Context, arg sqlc.UnlinkCollectiveRepositoryParams) (int64, error)
	listCollectiveRepositories     func(ctx context.Context, groupID pgtype.UUID) ([]sqlc.CollectiveRepository, error)
	getCollectiveRepository        func(ctx context.Context, arg sqlc.GetCollectiveRepositoryParams) (sqlc.CollectiveRepository, error)
	updateCollectiveRepositorySync func(ctx context.Context, arg sqlc.UpdateCollectiveRepositorySyncParams) error
	upsertRepositoryCommit         func(ctx context.Context, arg sqlc.UpsertRepositoryCommitParams) error
	listRepositoryCommits          func(ctx context.Context, arg sqlc.ListRepositoryCommitsParams) ([]sqlc.RepositoryCommit, error)
	countRepositoryCommits         func(ctx context.Context, arg sqlc.CountRepositoryCommitsParams) (int64, error)
	recordGitHubWebhookDelivery    func(ctx context.Context, arg sqlc.RecordGitHubWebhookDeliveryParams) (sqlc.RecordGitHubWebhookDeliveryRow, error)
	completeGitHubWebhookDelivery  func(ctx context.Context, arg sqlc.CompleteGitHubWebhookDeliveryParams) error

	// Pull request reads. The list reads answer an empty result when unstubbed,
	// because the collective and list surfaces that other tests drive now ask
	// them too; the personal totals, asked only by the route that serves them,
	// panic.
	listPullRequestCandidatesByTranscripts   func(ctx context.Context, arg sqlc.ListPullRequestCandidatesByTranscriptsParams) ([]sqlc.ListPullRequestCandidatesByTranscriptsRow, error)
	listAttachedPullRequestCandidatesByOwner func(ctx context.Context, arg sqlc.ListAttachedPullRequestCandidatesByOwnerParams) ([]sqlc.ListAttachedPullRequestCandidatesByOwnerRow, error)
	listAttachedPullRequestCandidatesByGroup func(ctx context.Context, arg sqlc.ListAttachedPullRequestCandidatesByGroupParams) ([]sqlc.ListAttachedPullRequestCandidatesByGroupRow, error)
	listCollectiveSharedRemotes              func(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListCollectiveSharedRemotesRow, error)
	getOwnerTranscriptTotals                 func(ctx context.Context, ownerID pgtype.UUID) (sqlc.GetOwnerTranscriptTotalsRow, error)
	listUsersByIDs                           func(ctx context.Context, ids []pgtype.UUID) ([]sqlc.User, error)
	listTagsByTranscriptIDs                  func(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListTagsByTranscriptIDsRow, error)

	// Writes a test drives directly. Unset, updateUserAttachSettings returns a
	// zero user, and createGroup, updateGroup and addGroupCreator panic as not
	// stubbed.
	updateUserAttachSettings func(ctx context.Context, arg sqlc.UpdateUserAttachSettingsParams) (sqlc.User, error)
	createGroup              func(ctx context.Context, arg sqlc.CreateGroupParams) (sqlc.Group, error)
	updateGroup              func(ctx context.Context, arg sqlc.UpdateGroupParams) (sqlc.Group, error)
	addGroupCreator          func(ctx context.Context, arg sqlc.AddGroupCreatorParams) error
	getNotificationEmail     func(ctx context.Context, userID pgtype.UUID) (sqlc.UserNotificationEmail, error)
	setEmailInvitations      func(ctx context.Context, arg sqlc.SetEmailInvitationsParams) (sqlc.UserNotificationEmail, error)
}

func (m *mockQuerier) IssueGitHubOrgSyncGeneration(ctx context.Context, id pgtype.UUID) (int64, error) {
	if m.issueGitHubOrgSyncGeneration != nil {
		return m.issueGitHubOrgSyncGeneration(ctx, id)
	}
	return 1, nil
}
func (m *mockQuerier) GetGitHubOrgSyncGenerationForUpdate(ctx context.Context, id pgtype.UUID) (int64, error) {
	if m.getGitHubOrgSyncGenerationForUpdate != nil {
		return m.getGitHubOrgSyncGenerationForUpdate(ctx, id)
	}
	return 1, nil
}
func (m *mockQuerier) DeleteUserOrgsOutsideSnapshot(ctx context.Context, arg sqlc.DeleteUserOrgsOutsideSnapshotParams) error {
	if m.deleteUserOrgsOutsideSnapshot != nil {
		return m.deleteUserOrgsOutsideSnapshot(ctx, arg)
	}
	return nil
}

// ---- CLI session ---------------------------------------------------------

func (m *mockQuerier) InsertCLISession(ctx context.Context, arg sqlc.InsertCLISessionParams) (pgtype.UUID, error) {
	if m.insertCLISession != nil {
		return m.insertCLISession(ctx, arg)
	}
	panic("InsertCLISession: not stubbed")
}

func (m *mockQuerier) GetCLISessionByState(ctx context.Context, oauthState string) (sqlc.CliAuthSession, error) {
	if m.getCLISessionByState != nil {
		return m.getCLISessionByState(ctx, oauthState)
	}
	panic("GetCLISessionByState: not stubbed")
}

func (m *mockQuerier) UpdateCLISessionWithCode(ctx context.Context, arg sqlc.UpdateCLISessionWithCodeParams) error {
	if m.updateCLISessionWithCode != nil {
		return m.updateCLISessionWithCode(ctx, arg)
	}
	panic("UpdateCLISessionWithCode: not stubbed")
}

func (m *mockQuerier) ExchangeCLISession(ctx context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
	if m.exchangeCLISession != nil {
		return m.exchangeCLISession(ctx, arg)
	}
	panic("ExchangeCLISession: not stubbed")
}

// ---- Users ---------------------------------------------------------------

func (m *mockQuerier) UpsertUser(ctx context.Context, arg sqlc.UpsertUserParams) (sqlc.User, error) {
	if m.upsertUser != nil {
		return m.upsertUser(ctx, arg)
	}
	panic("UpsertUser: not stubbed")
}

func (m *mockQuerier) UpsertUserByProvider(ctx context.Context, arg sqlc.UpsertUserByProviderParams) (sqlc.User, error) {
	if m.upsertUserByProvider != nil {
		return m.upsertUserByProvider(ctx, arg)
	}
	panic("UpsertUserByProvider: not stubbed")
}

func (m *mockQuerier) GetUserByID(ctx context.Context, id pgtype.UUID) (sqlc.User, error) {
	if m.getUserByID != nil {
		return m.getUserByID(ctx, id)
	}
	panic("GetUserByID: not stubbed")
}

func (m *mockQuerier) GetUserByUsername(ctx context.Context, githubUsername string) (sqlc.User, error) {
	if m.getUserByUsername != nil {
		return m.getUserByUsername(ctx, githubUsername)
	}
	panic("GetUserByUsername: not stubbed")
}

func (m *mockQuerier) SetUsername(ctx context.Context, arg sqlc.SetUsernameParams) (sqlc.User, error) {
	if m.setUsername != nil {
		return m.setUsername(ctx, arg)
	}
	panic("SetUsername: not stubbed")
}

func (m *mockQuerier) ConfirmOwnHandle(ctx context.Context, arg sqlc.ConfirmOwnHandleParams) (sqlc.User, error) {
	if m.confirmOwnHandle != nil {
		return m.confirmOwnHandle(ctx, arg)
	}
	panic("ConfirmOwnHandle: not stubbed")
}

func (m *mockQuerier) DeleteUser(ctx context.Context, id pgtype.UUID) error {
	if m.deleteUser != nil {
		return m.deleteUser(ctx, id)
	}
	panic("DeleteUser: not stubbed")
}

func (m *mockQuerier) UpdateUserDiscoverable(ctx context.Context, arg sqlc.UpdateUserDiscoverableParams) (sqlc.User, error) {
	if m.updateUserDiscoverable != nil {
		return m.updateUserDiscoverable(ctx, arg)
	}
	return sqlc.User{}, nil
}

// ---- API keys ------------------------------------------------------------

func (m *mockQuerier) CreateAPIKey(ctx context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error) {
	if m.createAPIKey != nil {
		return m.createAPIKey(ctx, arg)
	}
	panic("CreateAPIKey: not stubbed")
}

func (m *mockQuerier) GetAPIKeyByHash(ctx context.Context, keyHash string) (sqlc.GetAPIKeyByHashRow, error) {
	if m.getAPIKeyByHash != nil {
		return m.getAPIKeyByHash(ctx, keyHash)
	}
	panic("GetAPIKeyByHash: not stubbed")
}

func (m *mockQuerier) ListUserAPIKeys(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserAPIKeysRow, error) {
	if m.listUserAPIKeys != nil {
		return m.listUserAPIKeys(ctx, userID)
	}
	panic("ListUserAPIKeys: not stubbed")
}

func (m *mockQuerier) RevokeAPIKey(ctx context.Context, arg sqlc.RevokeAPIKeyParams) error {
	if m.revokeAPIKey != nil {
		return m.revokeAPIKey(ctx, arg)
	}
	panic("RevokeAPIKey: not stubbed")
}

func (m *mockQuerier) TouchAPIKeyLastUsed(ctx context.Context, id pgtype.UUID) error {
	if m.touchAPIKeyLastUsed != nil {
		return m.touchAPIKeyLastUsed(ctx, id)
	}
	panic("TouchAPIKeyLastUsed: not stubbed")
}

// ---- Stubs required by Querier interface but unused in auth tests --------
// These delegate to a shared panicStub so that an unexpected call gives a
// clear error message rather than a confusing nil-pointer panic.
// For transcript tests, we provide default no-op implementations to avoid
// having to stub every single method.

func (m *mockQuerier) CreateTranscript(ctx context.Context, arg sqlc.CreateTranscriptParams) (sqlc.Transcript, error) {
	if m.createTranscript != nil {
		return m.createTranscript(ctx, arg)
	}
	panic("CreateTranscript: not stubbed")
}

func (m *mockQuerier) GetTranscriptByID(ctx context.Context, id pgtype.UUID) (sqlc.Transcript, error) {
	if m.getTranscriptByID != nil {
		row, err := m.getTranscriptByID(ctx, id)
		// PostgreSQL supplies this constant default even for historical rows;
		// test rows created before the column existed model that same default.
		if err == nil && row.ContentRevision == 0 {
			row.ContentRevision = 1
		}
		return row, err
	}
	return sqlc.Transcript{}, nil
}

func (m *mockQuerier) GetTranscriptByIDForUpdate(ctx context.Context, id pgtype.UUID) (sqlc.Transcript, error) {
	return m.GetTranscriptByID(ctx, id)
}
func (m *mockQuerier) GetLatestRetractionVisibility(context.Context, pgtype.UUID) (string, error) {
	return "", pgx.ErrNoRows
}
func (m *mockQuerier) ListRetractionAudiences(context.Context, pgtype.UUID) ([]pgtype.UUID, error) {
	return nil, nil
}
func (m *mockQuerier) GetTranscriptGovernanceForUpdate(ctx context.Context, id pgtype.UUID) (sqlc.GetTranscriptGovernanceForUpdateRow, error) {
	if m.getTranscriptGovernanceForUpdate != nil {
		return m.getTranscriptGovernanceForUpdate(ctx, id)
	}
	// Default: derive the narrow row from the wide GetTranscriptByID stub, so
	// tests that stub only the wide getter keep working.
	if m.getTranscriptByID != nil {
		t, err := m.getTranscriptByID(ctx, id)
		if err != nil {
			return sqlc.GetTranscriptGovernanceForUpdateRow{}, err
		}
		return sqlc.GetTranscriptGovernanceForUpdateRow{
			ID: t.ID, Title: t.Title, Description: t.Description,
			Visibility: t.Visibility, LicenseID: t.LicenseID,
		}, nil
	}
	return sqlc.GetTranscriptGovernanceForUpdateRow{}, nil
}
func (m *mockQuerier) GetTranscriptIDByOwnerAndLocalID(ctx context.Context, arg sqlc.GetTranscriptIDByOwnerAndLocalIDParams) (pgtype.UUID, error) {
	if m.getTranscriptIDByOwnerAndLocalID != nil {
		return m.getTranscriptIDByOwnerAndLocalID(ctx, arg)
	}
	panic("GetTranscriptIDByOwnerAndLocalID: not stubbed")
}
func (m *mockQuerier) UpdateTranscriptByOwnerAndLocalID(ctx context.Context, arg sqlc.UpdateTranscriptByOwnerAndLocalIDParams) (sqlc.Transcript, error) {
	if m.updateTranscriptByOwnerAndLocalID != nil {
		return m.updateTranscriptByOwnerAndLocalID(ctx, arg)
	}
	return sqlc.Transcript{}, nil
}
func (m *mockQuerier) InsertTranscriptCommits(ctx context.Context, arg sqlc.InsertTranscriptCommitsParams) error {
	if m.insertTranscriptCommits != nil {
		return m.insertTranscriptCommits(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) DeleteTranscriptCommits(ctx context.Context, transcriptID pgtype.UUID) error {
	if m.deleteTranscriptCommits != nil {
		return m.deleteTranscriptCommits(ctx, transcriptID)
	}
	return nil
}
func (m *mockQuerier) ListTranscriptCommits(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.TranscriptCommit, error) {
	if m.listTranscriptCommits != nil {
		return m.listTranscriptCommits(ctx, transcriptID)
	}
	return nil, nil
}
func (m *mockQuerier) ListTranscriptCommitsForTranscripts(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.TranscriptCommit, error) {
	if m.listTranscriptCommitsForTranscripts != nil {
		return m.listTranscriptCommitsForTranscripts(ctx, transcriptIds)
	}
	return nil, nil
}
func (m *mockQuerier) UpdateTranscriptMetadata(ctx context.Context, arg sqlc.UpdateTranscriptMetadataParams) (sqlc.Transcript, error) {
	if m.updateTranscriptMetadata != nil {
		return m.updateTranscriptMetadata(ctx, arg)
	}
	return sqlc.Transcript{}, nil
}
func (m *mockQuerier) DeleteTranscript(ctx context.Context, id pgtype.UUID) error {
	return nil
}
func (m *mockQuerier) ListOwnerProjectIdentities(ctx context.Context, arg sqlc.ListOwnerProjectIdentitiesParams) ([]sqlc.ListOwnerProjectIdentitiesRow, error) {
	m.listOwnerProjectIdentitiesCalls++
	if m.listOwnerProjectIdentities != nil {
		return m.listOwnerProjectIdentities(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) CountOwnerTranscriptsInProject(ctx context.Context, arg sqlc.CountOwnerTranscriptsInProjectParams) (int64, error) {
	if m.countOwnerTranscriptsInProject != nil {
		return m.countOwnerTranscriptsInProject(ctx, arg)
	}
	return 0, nil
}
func (m *mockQuerier) ListProjectTranscriptsForViewer(ctx context.Context, arg sqlc.ListProjectTranscriptsForViewerParams) ([]sqlc.Transcript, error) {
	if m.listProjectTranscriptsForViewer != nil {
		return m.listProjectTranscriptsForViewer(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) UpsertOwnerOverride(ctx context.Context, arg sqlc.UpsertOwnerOverrideParams) (sqlc.OwnerOverride, error) {
	if m.upsertOwnerOverride != nil {
		return m.upsertOwnerOverride(ctx, arg)
	}
	return sqlc.OwnerOverride{}, nil
}
func (m *mockQuerier) DeleteOwnerOverride(ctx context.Context, arg sqlc.DeleteOwnerOverrideParams) (int64, error) {
	if m.deleteOwnerOverride != nil {
		return m.deleteOwnerOverride(ctx, arg)
	}
	return 0, nil
}
func (m *mockQuerier) GetOwnerOverride(ctx context.Context, arg sqlc.GetOwnerOverrideParams) (sqlc.OwnerOverride, error) {
	if m.getOwnerOverride != nil {
		return m.getOwnerOverride(ctx, arg)
	}
	return sqlc.OwnerOverride{}, nil
}
func (m *mockQuerier) ListTranscriptAssociationsByOwnerAndIDs(ctx context.Context, arg sqlc.ListTranscriptAssociationsByOwnerAndIDsParams) ([]sqlc.TranscriptAssociation, error) {
	if m.listTranscriptAssociationsByOwnerAndIDs != nil {
		return m.listTranscriptAssociationsByOwnerAndIDs(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) ListTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashes(ctx context.Context, arg sqlc.ListTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashesParams) ([]sqlc.TranscriptAssociation, error) {
	if m.listTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashes != nil {
		return m.listTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashes(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) InsertTranscriptAssociations(ctx context.Context, arg sqlc.InsertTranscriptAssociationsParams) error {
	if m.insertTranscriptAssociations != nil {
		return m.insertTranscriptAssociations(ctx, arg)
	}
	panic("InsertTranscriptAssociations: not stubbed")
}
func (m *mockQuerier) ListTranscriptAssociationIDsByOwner(ctx context.Context, arg sqlc.ListTranscriptAssociationIDsByOwnerParams) ([]string, error) {
	if m.listTranscriptAssociationIDsByOwner != nil {
		return m.listTranscriptAssociationIDsByOwner(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) SetTranscriptContentHash(ctx context.Context, arg sqlc.SetTranscriptContentHashParams) error {
	if m.setTranscriptContentHash != nil {
		return m.setTranscriptContentHash(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) SetAcceptedRequestOperationFingerprint(ctx context.Context, arg sqlc.SetAcceptedRequestOperationFingerprintParams) error {
	if m.setAcceptedRequestOperationFingerprint != nil {
		return m.setAcceptedRequestOperationFingerprint(ctx, arg)
	}
	return nil
}

func (m *mockQuerier) ListTranscriptAssociationsByTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.TranscriptAssociation, error) {
	if m.listTranscriptAssociationsByTranscript != nil {
		return m.listTranscriptAssociationsByTranscript(ctx, transcriptID)
	}
	return nil, nil
}
func (m *mockQuerier) GetTranscriptContentHash(ctx context.Context, id pgtype.UUID) (pgtype.Text, error) {
	if m.getTranscriptContentHash != nil {
		return m.getTranscriptContentHash(ctx, id)
	}
	return pgtype.Text{}, nil
}
func (m *mockQuerier) ListPullableTranscripts(ctx context.Context, arg sqlc.ListPullableTranscriptsParams) ([]sqlc.ListPullableTranscriptsRow, error) {
	if m.listPullableTranscripts != nil {
		return m.listPullableTranscripts(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) ListPullableTranscriptsByIDs(ctx context.Context, arg sqlc.ListPullableTranscriptsByIDsParams) ([]sqlc.ListPullableTranscriptsByIDsRow, error) {
	if m.listPullableTranscriptsByIDs != nil {
		return m.listPullableTranscriptsByIDs(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) ListPullableTranscriptsInCollective(ctx context.Context, arg sqlc.ListPullableTranscriptsInCollectiveParams) ([]sqlc.ListPullableTranscriptsInCollectiveRow, error) {
	if m.listPullableTranscriptsInCollective != nil {
		return m.listPullableTranscriptsInCollective(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) CountPullableTranscriptsInCollective(ctx context.Context, arg sqlc.CountPullableTranscriptsInCollectiveParams) (int64, error) {
	if m.countPullableTranscriptsInCollective != nil {
		return m.countPullableTranscriptsInCollective(ctx, arg)
	}
	return 0, nil
}
func (m *mockQuerier) CountPullableTranscripts(ctx context.Context, userID pgtype.UUID) (int64, error) {
	if m.countPullableTranscripts != nil {
		return m.countPullableTranscripts(ctx, userID)
	}
	return 0, nil
}
func (m *mockQuerier) CountTranscriptAnnotations(ctx context.Context, transcriptID pgtype.UUID) (int64, error) {
	if m.countTranscriptAnnotations != nil {
		return m.countTranscriptAnnotations(ctx, transcriptID)
	}
	return 0, nil
}

func (m *mockQuerier) CompareAndSwapContentIdentity(context.Context, sqlc.CompareAndSwapContentIdentityParams) (int64, error) {
	return 1, nil
}

func (m *mockQuerier) CompareAndSwapTranscriptBlob(ctx context.Context, arg sqlc.CompareAndSwapTranscriptBlobParams) (sqlc.Transcript, error) {
	if m.compareAndSwapTranscriptBlob != nil {
		return m.compareAndSwapTranscriptBlob(ctx, arg)
	}
	return sqlc.Transcript{}, nil
}
func (m *mockQuerier) CompareAndSwapWrappedDataKey(context.Context, sqlc.CompareAndSwapWrappedDataKeyParams) (int64, error) {
	return 0, nil
}
func (m *mockQuerier) DeleteTranscriptReturningDescriptor(ctx context.Context, id pgtype.UUID) (sqlc.DeleteTranscriptReturningDescriptorRow, error) {
	if m.deleteTranscriptReturningDescriptor != nil {
		return m.deleteTranscriptReturningDescriptor(ctx, id)
	}
	return sqlc.DeleteTranscriptReturningDescriptorRow{}, nil
}
func (m *mockQuerier) SetTranscriptPublishMetadataObject(ctx context.Context, arg sqlc.SetTranscriptPublishMetadataObjectParams) error {
	if m.setTranscriptPublishMetadataObject != nil {
		return m.setTranscriptPublishMetadataObject(ctx, arg)
	}
	return nil
}

// ReplaceTranscriptPublishMetadataObject defaults to one row, the answer for a
// row whose metadata key is still the expected one.
func (m *mockQuerier) ReplaceTranscriptPublishMetadataObject(ctx context.Context, arg sqlc.ReplaceTranscriptPublishMetadataObjectParams) (int64, error) {
	if m.replaceTranscriptPublishMetadataObject != nil {
		return m.replaceTranscriptPublishMetadataObject(ctx, arg)
	}
	return 1, nil
}
func (m *mockQuerier) RecordTranscriptContentRewrite(ctx context.Context, arg sqlc.RecordTranscriptContentRewriteParams) error {
	if m.recordTranscriptContentRewrite != nil {
		return m.recordTranscriptContentRewrite(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) InsertIntegrityResult(ctx context.Context, arg sqlc.InsertIntegrityResultParams) error {
	if m.insertIntegrityResult != nil {
		return m.insertIntegrityResult(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) ServedIntegrityForContent(ctx context.Context, arg sqlc.ServedIntegrityForContentParams) (sqlc.ServedIntegrityForContentRow, error) {
	if m.servedIntegrityForContent != nil {
		return m.servedIntegrityForContent(ctx, arg)
	}
	return sqlc.ServedIntegrityForContentRow{}, nil
}
func (m *mockQuerier) HasOpenIntegrityFlag(ctx context.Context, transcriptID pgtype.UUID) (bool, error) {
	if m.hasOpenIntegrityFlag != nil {
		return m.hasOpenIntegrityFlag(ctx, transcriptID)
	}
	return false, nil
}
func (m *mockQuerier) RecordIntegrityTombstone(ctx context.Context, transcriptID pgtype.UUID) error {
	if m.recordIntegrityTombstone != nil {
		return m.recordIntegrityTombstone(ctx, transcriptID)
	}
	return nil
}
func (m *mockQuerier) InheritIntegrityTombstone(ctx context.Context, arg sqlc.InheritIntegrityTombstoneParams) error {
	if m.inheritIntegrityTombstone != nil {
		return m.inheritIntegrityTombstone(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) ListIntegrityCandidates(ctx context.Context, arg sqlc.ListIntegrityCandidatesParams) ([]sqlc.Transcript, error) {
	if m.listIntegrityCandidates != nil {
		return m.listIntegrityCandidates(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) IsInIntegrityCheckedSet(ctx context.Context, id pgtype.UUID) (bool, error) {
	if m.isInIntegrityCheckedSet != nil {
		return m.isInIntegrityCheckedSet(ctx, id)
	}
	return false, nil
}
func (m *mockQuerier) ClaimIntegrityAttempt(ctx context.Context, arg sqlc.ClaimIntegrityAttemptParams) (int32, error) {
	if m.claimIntegrityAttempt != nil {
		return m.claimIntegrityAttempt(ctx, arg)
	}
	return 0, pgx.ErrNoRows
}
func (m *mockQuerier) CompleteIntegrityAttempt(ctx context.Context, arg sqlc.CompleteIntegrityAttemptParams) error {
	if m.completeIntegrityAttempt != nil {
		return m.completeIntegrityAttempt(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) ReleaseIntegrityAttempt(context.Context, sqlc.ReleaseIntegrityAttemptParams) error {
	return nil
}
func (m *mockQuerier) IsLegacyLineageContent(context.Context, sqlc.IsLegacyLineageContentParams) (bool, error) {
	return false, nil
}
func (m *mockQuerier) ListTranscriptDescriptorsForRewrap(context.Context, sqlc.ListTranscriptDescriptorsForRewrapParams) ([]sqlc.ListTranscriptDescriptorsForRewrapRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListApprovedTranscriptShareGroups(ctx context.Context, transcriptID pgtype.UUID) ([]pgtype.UUID, error) {
	if m.listApprovedTranscriptShareGroups != nil {
		return m.listApprovedTranscriptShareGroups(ctx, transcriptID)
	}
	return nil, nil
}

// ShareOpensToEveryReader answers that no share opens to every reader.
func (m *mockQuerier) ShareOpensToEveryReader(context.Context, sqlc.ShareOpensToEveryReaderParams) (bool, error) {
	return false, nil
}

// TranscriptOpenToEveryReader answers that no public collective opens the
// transcript; the grant is SQL, so its cases run against real PostgreSQL
// (TestPublicCollectiveReads).
func (m *mockQuerier) TranscriptOpenToEveryReader(ctx context.Context, transcriptID pgtype.UUID) (bool, error) {
	return false, nil
}
func (m *mockQuerier) GetOrCreateTag(ctx context.Context, name string) (sqlc.Tag, error) {
	if m.getOrCreateTag != nil {
		return m.getOrCreateTag(ctx, name)
	}
	return sqlc.Tag{}, nil
}
func (m *mockQuerier) GetTranscriptTags(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.Tag, error) {
	if m.getTranscriptTags != nil {
		return m.getTranscriptTags(ctx, transcriptID)
	}
	return nil, nil
}
func (m *mockQuerier) LinkTranscriptTag(ctx context.Context, arg sqlc.LinkTranscriptTagParams) error {
	if m.linkTranscriptTag != nil {
		return m.linkTranscriptTag(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) UnlinkTranscriptTags(ctx context.Context, transcriptID pgtype.UUID) error {
	if m.unlinkTranscriptTags != nil {
		return m.unlinkTranscriptTags(ctx, transcriptID)
	}
	return nil
}
func (m *mockQuerier) ListTags(ctx context.Context) ([]sqlc.ListTagsRow, error) {
	if m.listTags != nil {
		return m.listTags(ctx)
	}
	return nil, nil
}
func (m *mockQuerier) ListPopularTags(ctx context.Context, limit int32) ([]sqlc.ListPopularTagsRow, error) {
	if m.listPopularTags != nil {
		return m.listPopularTags(ctx, limit)
	}
	return nil, nil
}
func (m *mockQuerier) CreateGroup(ctx context.Context, arg sqlc.CreateGroupParams) (sqlc.Group, error) {
	if m.createGroup != nil {
		return m.createGroup(ctx, arg)
	}
	panic("CreateGroup: not stubbed")
}
func (m *mockQuerier) GetGroupByID(ctx context.Context, id pgtype.UUID) (sqlc.Group, error) {
	if m.getGroupByID != nil {
		return m.getGroupByID(ctx, id)
	}
	return sqlc.Group{}, nil
}
func (m *mockQuerier) UpdateGroup(ctx context.Context, arg sqlc.UpdateGroupParams) (sqlc.Group, error) {
	if m.updateGroup != nil {
		return m.updateGroup(ctx, arg)
	}
	panic("UpdateGroup: not stubbed")
}
func (m *mockQuerier) DeleteGroup(ctx context.Context, id pgtype.UUID) error {
	panic("DeleteGroup: not stubbed")
}
func (m *mockQuerier) ListUserGroups(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserGroupsRow, error) {
	if m.listUserGroups != nil {
		return m.listUserGroups(ctx, userID)
	}
	return nil, nil
}
func (m *mockQuerier) ListVisibleGroups(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListVisibleGroupsRow, error) {
	if m.listVisibleGroups != nil {
		return m.listVisibleGroups(ctx, userID)
	}
	panic("ListVisibleGroups: not stubbed")
}
func (m *mockQuerier) AddGroupCreator(ctx context.Context, arg sqlc.AddGroupCreatorParams) error {
	if m.addGroupCreator != nil {
		return m.addGroupCreator(ctx, arg)
	}
	panic("AddGroupCreator: not stubbed")
}
func (m *mockQuerier) JoinGroupSelf(ctx context.Context, arg sqlc.JoinGroupSelfParams) error {
	panic("JoinGroupSelf: not stubbed")
}
func (m *mockQuerier) AcceptInvitationMembership(ctx context.Context, arg sqlc.AcceptInvitationMembershipParams) (string, error) {
	panic("AcceptInvitationMembership: not stubbed")
}
func (m *mockQuerier) GetOpenGroupInvitationByUsername(ctx context.Context, arg sqlc.GetOpenGroupInvitationByUsernameParams) (sqlc.CollectiveInvitation, error) {
	panic("GetOpenGroupInvitationByUsername: not stubbed")
}
func (m *mockQuerier) DeleteExpiredGroupInvitationByUsername(ctx context.Context, arg sqlc.DeleteExpiredGroupInvitationByUsernameParams) error {
	panic("DeleteExpiredGroupInvitationByUsername: not stubbed")
}
func (m *mockQuerier) RelinkGroupInvitation(ctx context.Context, arg sqlc.RelinkGroupInvitationParams) error {
	panic("RelinkGroupInvitation: not stubbed")
}
func (m *mockQuerier) CountOpenGroupInvitations(ctx context.Context, groupID pgtype.UUID) (int32, error) {
	panic("CountOpenGroupInvitations: not stubbed")
}
func (m *mockQuerier) CreateGroupInvitation(ctx context.Context, arg sqlc.CreateGroupInvitationParams) (sqlc.CollectiveInvitation, error) {
	panic("CreateGroupInvitation: not stubbed")
}
func (m *mockQuerier) ListGroupInvitations(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListGroupInvitationsRow, error) {
	panic("ListGroupInvitations: not stubbed")
}
func (m *mockQuerier) RevokeGroupInvitation(ctx context.Context, arg sqlc.RevokeGroupInvitationParams) (int64, error) {
	panic("RevokeGroupInvitation: not stubbed")
}
func (m *mockQuerier) ListMyInvitations(ctx context.Context, inviteeID pgtype.UUID) ([]sqlc.ListMyInvitationsRow, error) {
	panic("ListMyInvitations: not stubbed")
}
func (m *mockQuerier) GetMyPendingInvitation(ctx context.Context, arg sqlc.GetMyPendingInvitationParams) (sqlc.CollectiveInvitation, error) {
	panic("GetMyPendingInvitation: not stubbed")
}
func (m *mockQuerier) GetMyPendingInvitationForUpdate(ctx context.Context, arg sqlc.GetMyPendingInvitationForUpdateParams) (sqlc.CollectiveInvitation, error) {
	panic("GetMyPendingInvitationForUpdate: not stubbed")
}
func (m *mockQuerier) DeleteInvitation(ctx context.Context, id pgtype.UUID) error {
	panic("DeleteInvitation: not stubbed")
}
func (m *mockQuerier) DeclineMyInvitation(ctx context.Context, arg sqlc.DeclineMyInvitationParams) (int64, error) {
	panic("DeclineMyInvitation: not stubbed")
}
func (m *mockQuerier) TakeDailyQuota(ctx context.Context, arg sqlc.TakeDailyQuotaParams) (int32, error) {
	panic("TakeDailyQuota: not stubbed")
}
func (m *mockQuerier) DeleteStaleDailyQuotas(ctx context.Context) error {
	panic("DeleteStaleDailyQuotas: not stubbed")
}
func (m *mockQuerier) GetNotificationEmail(ctx context.Context, userID pgtype.UUID) (sqlc.UserNotificationEmail, error) {
	if m.getNotificationEmail != nil {
		return m.getNotificationEmail(ctx, userID)
	}
	return sqlc.UserNotificationEmail{}, pgx.ErrNoRows
}
func (m *mockQuerier) SetNotificationEmail(ctx context.Context, arg sqlc.SetNotificationEmailParams) (sqlc.UserNotificationEmail, error) {
	panic("SetNotificationEmail: not stubbed")
}
func (m *mockQuerier) VerifyNotificationEmail(ctx context.Context, arg sqlc.VerifyNotificationEmailParams) (sqlc.UserNotificationEmail, error) {
	panic("VerifyNotificationEmail: not stubbed")
}
func (m *mockQuerier) RemoveNotificationEmail(ctx context.Context, userID pgtype.UUID) error {
	panic("RemoveNotificationEmail: not stubbed")
}
func (m *mockQuerier) SetEmailInvitations(ctx context.Context, arg sqlc.SetEmailInvitationsParams) (sqlc.UserNotificationEmail, error) {
	if m.setEmailInvitations != nil {
		return m.setEmailInvitations(ctx, arg)
	}
	panic("SetEmailInvitations: not stubbed")
}
func (m *mockQuerier) UnsubscribeInvitationEmails(ctx context.Context, userID pgtype.UUID) error {
	panic("UnsubscribeInvitationEmails: not stubbed")
}
func (m *mockQuerier) GetInvitationEmailRecipient(ctx context.Context, userID pgtype.UUID) (string, error) {
	panic("GetInvitationEmailRecipient: not stubbed")
}
func (m *mockQuerier) RemoveGroupMember(ctx context.Context, arg sqlc.RemoveGroupMemberParams) error {
	panic("RemoveGroupMember: not stubbed")
}
func (m *mockQuerier) GetGroupMember(ctx context.Context, arg sqlc.GetGroupMemberParams) (sqlc.GroupMember, error) {
	if m.getGroupMember != nil {
		return m.getGroupMember(ctx, arg)
	}
	panic("GetGroupMember: not stubbed")
}
func (m *mockQuerier) GetGroupMemberForShare(ctx context.Context, arg sqlc.GetGroupMemberForShareParams) (sqlc.GroupMember, error) {
	return m.GetGroupMember(ctx, sqlc.GetGroupMemberParams{GroupID: arg.GroupID, UserID: arg.UserID})
}
func (m *mockQuerier) GetGroupByIDForShare(ctx context.Context, id pgtype.UUID) (sqlc.Group, error) {
	return m.GetGroupByID(ctx, id)
}
func (m *mockQuerier) ListGroupMembers(ctx context.Context, arg sqlc.ListGroupMembersParams) ([]sqlc.ListGroupMembersRow, error) {
	panic("ListGroupMembers: not stubbed")
}
func (m *mockQuerier) ListGroupPendingMembers(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListGroupPendingMembersRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListLiveShareAttemptsForGroup(ctx context.Context, arg sqlc.ListLiveShareAttemptsForGroupParams) ([]sqlc.ListLiveShareAttemptsForGroupRow, error) {
	if m.listLiveShareAttemptsForGroup != nil {
		return m.listLiveShareAttemptsForGroup(ctx, arg)
	}
	panic("ListLiveShareAttemptsForGroup: not stubbed")
}
func (m *mockQuerier) ListOwnerProjectShareCandidates(ctx context.Context, arg sqlc.ListOwnerProjectShareCandidatesParams) ([]sqlc.ListOwnerProjectShareCandidatesRow, error) {
	if m.listOwnerProjectShareCandidates != nil {
		return m.listOwnerProjectShareCandidates(ctx, arg)
	}
	panic("ListOwnerProjectShareCandidates: not stubbed")
}
func (m *mockQuerier) ListOwnerContributableTranscripts(ctx context.Context, arg sqlc.ListOwnerContributableTranscriptsParams) ([]sqlc.ListOwnerContributableTranscriptsRow, error) {
	if m.listOwnerContributableTranscripts != nil {
		return m.listOwnerContributableTranscripts(ctx, arg)
	}
	panic("ListOwnerContributableTranscripts: not stubbed")
}
func (m *mockQuerier) GetLatestShareAttempt(ctx context.Context, arg sqlc.GetLatestShareAttemptParams) (sqlc.TranscriptShareAttempt, error) {
	return sqlc.TranscriptShareAttempt{}, pgx.ErrNoRows
}
func (m *mockQuerier) ListShareAttempts(ctx context.Context, arg sqlc.ListShareAttemptsParams) ([]sqlc.TranscriptShareAttempt, error) {
	panic("ListShareAttempts: not stubbed")
}
func (m *mockQuerier) ListOwnerSelectionShareStates(ctx context.Context, arg sqlc.ListOwnerSelectionShareStatesParams) ([]sqlc.ListOwnerSelectionShareStatesRow, error) {
	if m.listOwnerSelectionShareStates != nil {
		return m.listOwnerSelectionShareStates(ctx, arg)
	}
	panic("ListOwnerSelectionShareStates: not stubbed")
}
func (m *mockQuerier) UnshareTranscript(ctx context.Context, arg sqlc.UnshareTranscriptParams) error {
	panic("UnshareTranscript: not stubbed")
}
func (m *mockQuerier) TranscriptHasLiveShareAttempt(ctx context.Context, transcriptID pgtype.UUID) (bool, error) {
	panic("TranscriptHasLiveShareAttempt: not stubbed")
}
func (m *mockQuerier) ListTranscriptShares(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptSharesRow, error) {
	panic("ListTranscriptShares: not stubbed")
}
func (m *mockQuerier) ListGroupTranscripts(ctx context.Context, arg sqlc.ListGroupTranscriptsParams) ([]sqlc.ListGroupTranscriptsRow, error) {
	panic("ListGroupTranscripts: not stubbed")
}
func (m *mockQuerier) RemoveGroupTranscript(ctx context.Context, arg sqlc.RemoveGroupTranscriptParams) error {
	panic("RemoveGroupTranscript: not stubbed")
}

// ---- Share extended methods (signalling layer) ---------------------------

func (m *mockQuerier) ShareTranscriptWithStatus(ctx context.Context, arg sqlc.ShareTranscriptWithStatusParams) error {
	if m.shareTranscriptWithStatus != nil {
		return m.shareTranscriptWithStatus(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) ListSharesByTranscriptIDs(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListSharesByTranscriptIDsRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListPendingGroupShares(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListPendingGroupSharesRow, error) {
	return nil, nil
}
func (m *mockQuerier) UpdateShareStatus(ctx context.Context, arg sqlc.UpdateShareStatusParams) (int64, error) {
	return 1, nil
}
func (m *mockQuerier) BatchUpdateShareStatus(ctx context.Context, arg sqlc.BatchUpdateShareStatusParams) ([]pgtype.UUID, error) {
	return nil, nil
}

// ---- GitHub org methods --------------------------------------------------

func (m *mockQuerier) UpsertUserGitHubOrg(ctx context.Context, arg sqlc.UpsertUserGitHubOrgParams) error {
	return nil
}
func (m *mockQuerier) DeleteStaleUserOrgs(ctx context.Context, arg sqlc.DeleteStaleUserOrgsParams) error {
	return nil
}
func (m *mockQuerier) ListUserVisibleOrgs(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserVisibleOrgsRow, error) {
	if m.listUserVisibleOrgs != nil {
		return m.listUserVisibleOrgs(ctx, userID)
	}
	return nil, nil
}
func (m *mockQuerier) ListUserAllOrgs(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserAllOrgsRow, error) {
	if m.listUserAllOrgs != nil {
		return m.listUserAllOrgs(ctx, userID)
	}
	return nil, nil
}
func (m *mockQuerier) SetOrgVisibility(ctx context.Context, arg sqlc.SetOrgVisibilityParams) error {
	return nil
}
func (m *mockQuerier) GetUserVisibleOrgsByUsername(ctx context.Context, githubUsername string) ([]sqlc.GetUserVisibleOrgsByUsernameRow, error) {
	if m.getUserVisibleOrgsByUsername != nil {
		return m.getUserVisibleOrgsByUsername(ctx, githubUsername)
	}
	return nil, nil
}
func (m *mockQuerier) ListVisibleOrgsByUserIDs(ctx context.Context, userIds []pgtype.UUID) ([]sqlc.ListVisibleOrgsByUserIDsRow, error) {
	return nil, nil
}
func (m *mockQuerier) SearchOrgs(ctx context.Context, arg sqlc.SearchOrgsParams) ([]sqlc.SearchOrgsRow, error) {
	return nil, nil
}
func (m *mockQuerier) GetOrgStats(ctx context.Context, login string) (sqlc.GetOrgStatsRow, error) {
	return sqlc.GetOrgStatsRow{}, nil
}
func (m *mockQuerier) ListOrgMembers(ctx context.Context, login string) ([]sqlc.ListOrgMembersRow, error) {
	return nil, nil
}

// ---- Attestation methods -------------------------------------------------

func (m *mockQuerier) CreateAttestation(ctx context.Context, arg sqlc.CreateAttestationParams) (sqlc.Attestation, error) {
	return sqlc.Attestation{}, nil
}
func (m *mockQuerier) DeleteAttestation(ctx context.Context, arg sqlc.DeleteAttestationParams) error {
	return nil
}
func (m *mockQuerier) ListTranscriptAttestations(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptAttestationsRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListAttestationsByTranscriptIDs(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListAttestationsByTranscriptIDsRow, error) {
	return nil, nil
}
func (m *mockQuerier) GetGroupTranscriptStats(ctx context.Context, arg sqlc.GetGroupTranscriptStatsParams) (sqlc.GetGroupTranscriptStatsRow, error) {
	return sqlc.GetGroupTranscriptStatsRow{}, nil
}
func (m *mockQuerier) ListAllGroups(ctx context.Context) ([]sqlc.ListAllGroupsRow, error) {
	if m.listAllGroups != nil {
		return m.listAllGroups(ctx)
	}
	return nil, nil
}
func (m *mockQuerier) SearchCollectives(ctx context.Context, arg sqlc.SearchCollectivesParams) ([]sqlc.SearchCollectivesRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListCollectivesByGitHubOrg(ctx context.Context, arg sqlc.ListCollectivesByGitHubOrgParams) ([]sqlc.ListCollectivesByGitHubOrgRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListOwnerCollectiveContributions(ctx context.Context, ownerID pgtype.UUID) ([]sqlc.ListOwnerCollectiveContributionsRow, error) {
	if m.listOwnerCollectiveContributions != nil {
		return m.listOwnerCollectiveContributions(ctx, ownerID)
	}
	panic("ListOwnerCollectiveContributions: not stubbed")
}
func (m *mockQuerier) ListOwnerCollectiveSubmissions(ctx context.Context, arg sqlc.ListOwnerCollectiveSubmissionsParams) ([]sqlc.ListOwnerCollectiveSubmissionsRow, error) {
	if m.listOwnerCollectiveSubmissions != nil {
		return m.listOwnerCollectiveSubmissions(ctx, arg)
	}
	panic("ListOwnerCollectiveSubmissions: not stubbed")
}
func (m *mockQuerier) ListProjectCollectiveRollup(ctx context.Context, arg sqlc.ListProjectCollectiveRollupParams) ([]sqlc.ListProjectCollectiveRollupRow, error) {
	if m.listProjectCollectiveRollup != nil {
		return m.listProjectCollectiveRollup(ctx, arg)
	}
	panic("ListProjectCollectiveRollup: not stubbed")
}
func (m *mockQuerier) ListTranscriptCollectivesForViewer(ctx context.Context, arg sqlc.ListTranscriptCollectivesForViewerParams) ([]sqlc.ListTranscriptCollectivesForViewerRow, error) {
	if m.listTranscriptCollectivesForViewer != nil {
		return m.listTranscriptCollectivesForViewer(ctx, arg)
	}
	panic("ListTranscriptCollectivesForViewer: not stubbed")
}
func (m *mockQuerier) HasUserVisibleOrg(ctx context.Context, arg sqlc.HasUserVisibleOrgParams) (bool, error) {
	if m.hasUserVisibleOrg != nil {
		return m.hasUserVisibleOrg(ctx, arg)
	}
	return false, nil
}
func (m *mockQuerier) UpdateMemberRole(ctx context.Context, arg sqlc.UpdateMemberRoleParams) error {
	return nil
}
func (m *mockQuerier) ListGroupModelBreakdown(ctx context.Context, arg sqlc.ListGroupModelBreakdownParams) ([]sqlc.ListGroupModelBreakdownRow, error) {
	return nil, nil
}
func (m *mockQuerier) ListGroupContributors(ctx context.Context, arg sqlc.ListGroupContributorsParams) ([]sqlc.ListGroupContributorsRow, error) {
	return nil, nil
}
func (m *mockQuerier) BulkUpsertAnnotations(ctx context.Context, arg sqlc.BulkUpsertAnnotationsParams) ([]sqlc.BulkUpsertAnnotationsRow, error) {
	if m.bulkUpsertAnnotations != nil {
		return m.bulkUpsertAnnotations(ctx, arg)
	}
	panic("BulkUpsertAnnotations: not stubbed")
}
func (m *mockQuerier) ListAnnotationContentHashesByOwner(ctx context.Context, ownerID pgtype.UUID) ([]string, error) {
	if m.listAnnotationContentHashesByOwner != nil {
		return m.listAnnotationContentHashesByOwner(ctx, ownerID)
	}
	panic("ListAnnotationContentHashesByOwner: not stubbed")
}
func (m *mockQuerier) ListOwnerAnnotationHashesForTranscriptIDs(ctx context.Context, arg sqlc.ListOwnerAnnotationHashesForTranscriptIDsParams) ([]sqlc.ListOwnerAnnotationHashesForTranscriptIDsRow, error) {
	if m.listOwnerAnnotationHashesForTranscriptIDs != nil {
		return m.listOwnerAnnotationHashesForTranscriptIDs(ctx, arg)
	}
	return nil, nil
}
func (m *mockQuerier) DeleteAnnotationByContentHash(ctx context.Context, arg sqlc.DeleteAnnotationByContentHashParams) error {
	if m.deleteAnnotationByContentHash != nil {
		return m.deleteAnnotationByContentHash(ctx, arg)
	}
	panic("DeleteAnnotationByContentHash: not stubbed")
}
func (m *mockQuerier) CreateManualAnnotation(ctx context.Context, arg sqlc.CreateManualAnnotationParams) (sqlc.Annotation, error) {
	if m.createManualAnnotation != nil {
		return m.createManualAnnotation(ctx, arg)
	}
	panic("CreateManualAnnotation: not stubbed")
}
func (m *mockQuerier) ListAnnotationsByTranscriptID(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.Annotation, error) {
	if m.listAnnotationsByTranscriptID != nil {
		return m.listAnnotationsByTranscriptID(ctx, transcriptID)
	}
	panic("ListAnnotationsByTranscriptID: not stubbed")
}
func (m *mockQuerier) ListUserSharesInGroup(ctx context.Context, arg sqlc.ListUserSharesInGroupParams) ([]sqlc.ListUserSharesInGroupRow, error) {
	return nil, nil
}
func (m *mockQuerier) RetractUserSharesInGroup(ctx context.Context, arg sqlc.RetractUserSharesInGroupParams) error {
	return nil
}
func (m *mockQuerier) ListGroupOwnersForTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]pgtype.UUID, error) {
	return nil, nil
}
func (m *mockQuerier) ListSubmittedCollectiveOwnersForTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]pgtype.UUID, error) {
	return nil, nil
}

// ---- Collective repository / GitHub App methods --------------------------

func (m *mockQuerier) SetGroupLinkedGitHubOrg(ctx context.Context, arg sqlc.SetGroupLinkedGitHubOrgParams) error {
	if m.setGroupLinkedGitHubOrg != nil {
		return m.setGroupLinkedGitHubOrg(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) UpsertGitHubAppInstallation(ctx context.Context, arg sqlc.UpsertGitHubAppInstallationParams) error {
	if m.upsertGitHubAppInstallation != nil {
		return m.upsertGitHubAppInstallation(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) GetGitHubAppInstallation(ctx context.Context, installationID int64) (sqlc.GithubAppInstallation, error) {
	if m.getGitHubAppInstallation != nil {
		return m.getGitHubAppInstallation(ctx, installationID)
	}
	panic("GetGitHubAppInstallation: not stubbed")
}
func (m *mockQuerier) LinkCollectiveRepository(ctx context.Context, arg sqlc.LinkCollectiveRepositoryParams) (sqlc.CollectiveRepository, error) {
	if m.linkCollectiveRepository != nil {
		return m.linkCollectiveRepository(ctx, arg)
	}
	panic("LinkCollectiveRepository: not stubbed")
}
func (m *mockQuerier) UnlinkCollectiveRepository(ctx context.Context, arg sqlc.UnlinkCollectiveRepositoryParams) (int64, error) {
	if m.unlinkCollectiveRepository != nil {
		return m.unlinkCollectiveRepository(ctx, arg)
	}
	panic("UnlinkCollectiveRepository: not stubbed")
}
func (m *mockQuerier) ListCollectiveRepositories(ctx context.Context, groupID pgtype.UUID) ([]sqlc.CollectiveRepository, error) {
	if m.listCollectiveRepositories != nil {
		return m.listCollectiveRepositories(ctx, groupID)
	}
	panic("ListCollectiveRepositories: not stubbed")
}
func (m *mockQuerier) GetCollectiveRepository(ctx context.Context, arg sqlc.GetCollectiveRepositoryParams) (sqlc.CollectiveRepository, error) {
	if m.getCollectiveRepository != nil {
		return m.getCollectiveRepository(ctx, arg)
	}
	panic("GetCollectiveRepository: not stubbed")
}
func (m *mockQuerier) UpdateCollectiveRepositorySync(ctx context.Context, arg sqlc.UpdateCollectiveRepositorySyncParams) error {
	if m.updateCollectiveRepositorySync != nil {
		return m.updateCollectiveRepositorySync(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) UpsertRepositoryCommit(ctx context.Context, arg sqlc.UpsertRepositoryCommitParams) error {
	if m.upsertRepositoryCommit != nil {
		return m.upsertRepositoryCommit(ctx, arg)
	}
	return nil
}
func (m *mockQuerier) ListRepositoryCommits(ctx context.Context, arg sqlc.ListRepositoryCommitsParams) ([]sqlc.RepositoryCommit, error) {
	if m.listRepositoryCommits != nil {
		return m.listRepositoryCommits(ctx, arg)
	}
	panic("ListRepositoryCommits: not stubbed")
}
func (m *mockQuerier) CountRepositoryCommits(ctx context.Context, arg sqlc.CountRepositoryCommitsParams) (int64, error) {
	if m.countRepositoryCommits != nil {
		return m.countRepositoryCommits(ctx, arg)
	}
	return 0, nil
}

func (m *mockQuerier) RecordGitHubWebhookDelivery(ctx context.Context, arg sqlc.RecordGitHubWebhookDeliveryParams) (sqlc.RecordGitHubWebhookDeliveryRow, error) {
	if m.recordGitHubWebhookDelivery != nil {
		return m.recordGitHubWebhookDelivery(ctx, arg)
	}
	return sqlc.RecordGitHubWebhookDeliveryRow{Status: "pending"}, nil
}

func (m *mockQuerier) CompleteGitHubWebhookDelivery(ctx context.Context, arg sqlc.CompleteGitHubWebhookDeliveryParams) error {
	if m.completeGitHubWebhookDelivery != nil {
		return m.completeGitHubWebhookDelivery(ctx, arg)
	}
	return nil
}

// ----------------------------------------------------------------------------
// mockTranscriptBlobStore records encrypted-store calls for handler tests.
// ----------------------------------------------------------------------------

type mockTranscriptBlobStore struct {
	mu           sync.Mutex
	objects      map[storage.ObjectKey][]byte
	uploadedKeys []string
	uploadErr    error
	deletedKeys  []string
	deleteErr    error
	metadata     fakeMetadataStore
}

func (m *mockTranscriptBlobStore) seedBody(key string, body []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.objects == nil {
		m.objects = make(map[storage.ObjectKey][]byte)
	}
	m.objects[storage.ObjectKey(key)] = append([]byte(nil), body...)
}

// fakeMetadataStore keeps publish metadata objects for a test blob store, so
// an authoritative publish through a fake keeps its metadata the way the
// encrypted store does.
type fakeMetadataStore struct {
	mu      sync.Mutex
	objects map[storage.ObjectKey][]byte
}

// writeGeneration writes the body through write, the fake's own Write, so a
// wrapper that overrides Write keeps its hooks, then keeps the metadata.
func (f *fakeMetadataStore) writeGeneration(ctx context.Context, id uuid.UUID, body, metadata []byte, write func(context.Context, uuid.UUID, []byte) (storage.BlobDescriptor, storage.ContentIdentity, error)) (storage.BlobDescriptor, storage.ContentIdentity, *storage.MetadataObject, error) {
	d, identity, err := write(ctx, id, body)
	if err != nil || metadata == nil {
		return d, identity, nil, err
	}
	key := storage.ObjectKey("transcripts/" + uuid.NewString() + ".bin")
	m, err := storage.NewMetadataObject(key, schema.ComputeTranscriptHash(metadata), int64(len(metadata)))
	if err != nil {
		return storage.BlobDescriptor{}, storage.ContentIdentity{}, nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.objects == nil {
		f.objects = make(map[storage.ObjectKey][]byte)
	}
	f.objects[key] = append([]byte(nil), metadata...)
	return d, identity, &m, nil
}

func (f *fakeMetadataStore) read(m storage.MetadataObject) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	stored, ok := f.objects[m.Key()]
	if !ok {
		return nil, storage.ErrObjectAbsentProvider
	}
	return append([]byte(nil), stored...), nil
}

func (f *fakeMetadataStore) delete(m storage.MetadataObject) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, m.Key())
}

func (m *mockTranscriptBlobStore) Write(_ context.Context, _ uuid.UUID, content []byte) (storage.BlobDescriptor, storage.ContentIdentity, error) {
	if m.uploadErr != nil {
		return storage.BlobDescriptor{}, storage.ContentIdentity{}, m.uploadErr
	}
	key := "transcripts/" + uuid.NewString() + ".bin"
	m.mu.Lock()
	m.uploadedKeys = append(m.uploadedKeys, key)
	if m.objects == nil {
		m.objects = make(map[storage.ObjectKey][]byte)
	}
	m.objects[storage.ObjectKey(key)] = append([]byte(nil), content...)
	m.mu.Unlock()
	descriptor, err := storage.NewBlobDescriptor(storage.ObjectKey(key), []byte("test-wrapped-key"), storage.EncryptionAES256GCMRandomNonceV1, 1)
	if err != nil {
		return storage.BlobDescriptor{}, storage.ContentIdentity{}, err
	}
	identity, err := storage.NewContentIdentity(schema.ComputeTranscriptHash(content), int64(len(content)))
	return descriptor, identity, err
}

func (m *mockTranscriptBlobStore) Read(_ context.Context, _ uuid.UUID, descriptor storage.BlobDescriptor, loaded storage.LoadedContentIdentity) ([]byte, storage.ContentIdentity, error) {
	m.mu.Lock()
	body, ok := m.objects[descriptor.ObjectKey()]
	body = append([]byte(nil), body...)
	m.mu.Unlock()
	if !ok {
		return nil, storage.ContentIdentity{}, errors.New("mock transcript blob read not configured")
	}
	actual, err := storage.NewContentIdentity(schema.ComputeTranscriptHash(body), int64(len(body)))
	if err != nil {
		return nil, storage.ContentIdentity{}, err
	}
	if expected, known := loaded.Known(); known && expected != actual {
		return nil, storage.ContentIdentity{}, storage.ErrObjectIntegrityUncertain
	}
	return body, actual, nil
}
func (m *mockTranscriptBlobStore) ReadBounded(ctx context.Context, id uuid.UUID, d storage.BlobDescriptor, loaded storage.LoadedContentIdentity, limit int64) ([]byte, storage.ContentIdentity, error) {
	return boundedFakeRead(ctx, id, d, loaded, limit, m.Read)
}

func boundedFakeRead(ctx context.Context, id uuid.UUID, d storage.BlobDescriptor, loaded storage.LoadedContentIdentity, limit int64, read func(context.Context, uuid.UUID, storage.BlobDescriptor, storage.LoadedContentIdentity) ([]byte, storage.ContentIdentity, error)) ([]byte, storage.ContentIdentity, error) {
	if err := ctx.Err(); err != nil {
		return nil, storage.ContentIdentity{}, err
	}
	body, identity, err := read(ctx, id, d, loaded)
	if err != nil {
		return nil, storage.ContentIdentity{}, err
	}
	if limit < storage.CiphertextOverheadBytes || int64(len(body)) > limit-storage.CiphertextOverheadBytes {
		return nil, storage.ContentIdentity{}, storage.ErrObjectLookupUncertain
	}
	return body, identity, nil
}

func (*mockTranscriptBlobStore) Rewrap(context.Context, uuid.UUID, storage.BlobDescriptor) (storage.BlobDescriptor, error) {
	return storage.BlobDescriptor{}, errors.New("mock transcript blob rewrap not configured")
}
func (m *mockTranscriptBlobStore) Delete(_ context.Context, descriptor storage.BlobDescriptor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletedKeys = append(m.deletedKeys, string(descriptor.ObjectKey()))
	if m.deleteErr == nil {
		delete(m.objects, descriptor.ObjectKey())
	}
	return m.deleteErr
}

// errFakeStoresNoMetadata is what a test blob store that keeps no metadata
// returns from ReadMetadata. It is deliberately not a typed absence,
// so such a fake can never be mistaken for a row whose metadata object is
// missing.
var errFakeStoresNoMetadata = errors.New("test blob store stores no publish metadata")

func (*mockTranscriptBlobStore) WriteRecorded(context.Context, uuid.UUID, []byte, func(storage.BlobDescriptor, storage.ContentIdentity) error) error {
	panic("WriteRecorded: not used by this double")
}

func (s *mockTranscriptBlobStore) WriteGeneration(ctx context.Context, id uuid.UUID, body []byte, metadata []byte) (storage.BlobDescriptor, storage.ContentIdentity, *storage.MetadataObject, error) {
	return s.metadata.writeGeneration(ctx, id, body, metadata, s.Write)
}
func (s *mockTranscriptBlobStore) ReadMetadata(_ context.Context, _ uuid.UUID, _ storage.BlobDescriptor, m storage.MetadataObject) ([]byte, error) {
	return s.metadata.read(m)
}
func (s *mockTranscriptBlobStore) DeleteMetadata(_ context.Context, m storage.MetadataObject) error {
	s.metadata.delete(m)
	return nil
}

// Compile-time assertion: mockQuerier must satisfy Querier.
var _ Querier = (*mockQuerier)(nil)

// ----------------------------------------------------------------------------
// Helpers
// ----------------------------------------------------------------------------

// minimalConfig returns a config with enough fields populated that the
// handler constructor will not panic. GitHub OAuth flows are not exercised
// in unit tests, so those fields can be empty.
func minimalConfig() *config.Config {
	return &config.Config{
		BaseURL:     "https://example.com",
		FrontendURL: "https://app.example.com",
		JWTSecret:   "test-jwt-secret-unused-in-these-tests",
	}
}

// newTestHandler builds a *Handler whose DB access goes through the supplied
// mock. blobs is optional for tests that do not exercise transcript content.
func newTestHandler(q Querier, blobs storage.TranscriptBlobStore) *Handler {
	titles, err := redact.NewTitlePipeline()
	if err != nil {
		panic(err)
	}
	return &Handler{
		cfg:                   minimalConfig(),
		queries:               q,
		blobs:                 blobs,
		titles:                titles,
		preservationEvaluator: productionObservedModelPreservationEvaluator{},
		scanContent:           scanner.ScanForSecrets,
		// The same labeler production wires, so a unit test never observes a
		// resolver the served handler does not have.
		projectNames: projectname.Resolver{Label: schema.RemoteLabel},
	}
}

// decodeError reads the JSON {"error": "..."} body written by writeError.
func decodeError(t *testing.T, body []byte) string {
	t.Helper()
	var resp map[string]string
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("failed to decode error body %q: %v", body, err)
	}
	return resp["error"]
}

// pgUUIDFrom converts a uuid.UUID into pgtype.UUID.
func pgUUIDFrom(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

// pgText creates a non-null pgtype.Text.
func pgText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: true}
}

// ----------------------------------------------------------------------------
// TestCLILogin_PortValidation
// ----------------------------------------------------------------------------

func TestCLILogin_PortValidation(t *testing.T) {
	type testCase struct {
		name       string
		port       string
		state      string
		wantStatus int
		wantErrMsg string
	}

	cases := []testCase{
		{
			name:       "missing port",
			port:       "",
			state:      "abc",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Missing port or state parameter",
		},
		{
			name:       "missing state",
			port:       "8080",
			state:      "",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Missing port or state parameter",
		},
		{
			name:       "non-numeric port",
			port:       "not-a-port",
			state:      "abc",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Invalid port parameter",
		},
		{
			name:       "port below minimum (0)",
			port:       "0",
			state:      "abc",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Port must be between 1024 and 65535",
		},
		{
			name:       "port below minimum (1023)",
			port:       "1023",
			state:      "abc",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Port must be between 1024 and 65535",
		},
		{
			name:       "port above maximum (65536)",
			port:       "65536",
			state:      "abc",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Port must be between 1024 and 65535",
		},
		{
			name:       "port above maximum (99999)",
			port:       "99999",
			state:      "abc",
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "Port must be between 1024 and 65535",
		},
	}

	// Valid-port cases require a DB insert; we stub InsertCLISession to
	// return success so we can verify the handler proceeds past validation
	// (it will try to redirect to GitHub, which is fine for this test).
	validPortCases := []testCase{
		{name: "minimum valid port (1024)", port: "1024", state: "abc", wantStatus: http.StatusTemporaryRedirect},
		{name: "common valid port (8080)", port: "8080", state: "abc", wantStatus: http.StatusTemporaryRedirect},
		{name: "maximum valid port (65535)", port: "65535", state: "abc", wantStatus: http.StatusTemporaryRedirect},
	}

	// Error path: no DB access needed because validation fires first.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(&mockQuerier{}, nil)

			target := "/api/v1/auth/cli/login"
			if tc.port != "" || tc.state != "" {
				target += "?"
				if tc.port != "" {
					target += "port=" + tc.port
				}
				if tc.port != "" && tc.state != "" {
					target += "&"
				}
				if tc.state != "" {
					target += "state=" + tc.state
				}
			}
			r := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()

			h.CLILogin(w, r)

			if w.Code != tc.wantStatus {
				t.Errorf("status: got %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantErrMsg != "" {
				got := decodeError(t, w.Body.Bytes())
				if got != tc.wantErrMsg {
					t.Errorf("error message: got %q, want %q", got, tc.wantErrMsg)
				}
			}
		})
	}

	// Success path: stub the DB so InsertCLISession succeeds.
	for _, tc := range validPortCases {
		t.Run(tc.name, func(t *testing.T) {
			sessionID := pgUUIDFrom(uuid.New())
			q := &mockQuerier{
				insertCLISession: func(_ context.Context, arg sqlc.InsertCLISessionParams) (pgtype.UUID, error) {
					return sessionID, nil
				},
			}
			h := newTestHandler(q, nil)

			r := httptest.NewRequest(http.MethodGet,
				"/api/v1/auth/cli/login?port="+tc.port+"&state="+tc.state, nil)
			w := httptest.NewRecorder()

			h.CLILogin(w, r)

			if w.Code != tc.wantStatus {
				t.Errorf("status: got %d, want %d (body: %s)", w.Code, tc.wantStatus, w.Body.String())
			}
		})
	}
}

// ----------------------------------------------------------------------------
// TestCLIExchange — the high-risk endpoint that creates API keys
// ----------------------------------------------------------------------------

// validExchangeSession returns a CliAuthSession that represents a session
// ready to be exchanged: exchange_code set, user_id set, not yet exchanged.
func validExchangeSession(exchangeCode string, cliState string, userID uuid.UUID, username string) sqlc.CliAuthSession {
	return sqlc.CliAuthSession{
		ID:           pgUUIDFrom(uuid.New()),
		OauthState:   "some-oauth-state",
		CliPort:      9999,
		CliState:     cliState,
		ExchangeCode: pgText(exchangeCode),
		UserID:       pgUUIDFrom(userID),
		Username:     pgText(username),
		// ExchangedAt left zero (not yet exchanged)
	}
}

// validAPIKey returns an ApiKey row that CreateAPIKey would return.
func validAPIKey(userID uuid.UUID) sqlc.ApiKey {
	return sqlc.ApiKey{
		ID:        pgUUIDFrom(uuid.New()),
		UserID:    pgUUIDFrom(userID),
		KeyHash:   "fake-hash",
		KeyPrefix: "peasant_fa",
	}
}

// postCLIExchange builds and fires a POST /api/v1/auth/cli/exchange request.
func postCLIExchange(t *testing.T, h *Handler, code, state string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(CLIExchangeRequest{Code: code, State: state})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/cli/exchange", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.CLIExchange(w, r)
	return w
}

// TestCLIExchange_MissingFields verifies that omitting code or state yields 400.
func TestCLIExchange_MissingFields(t *testing.T) {
	cases := []struct {
		name  string
		code  string
		state string
	}{
		{"missing code", "", "some-state"},
		{"missing state", "some-code", ""},
		{"both missing", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(&mockQuerier{}, nil)
			w := postCLIExchange(t, h, tc.code, tc.state)
			if w.Code != http.StatusBadRequest {
				t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
			}
		})
	}
}

// TestCLIExchange_Success exercises the happy path: a valid code+state pair
// causes ExchangeCLISession to return a session, the handler issues an API
// key, and the response is 200 with the expected JSON fields.
func TestCLIExchange_Success(t *testing.T) {
	const exchangeCode = "abc123def456abc123def456abc123de"
	const cliState = "my-cli-state"
	userID := uuid.New()
	const username = "testuser"

	session := validExchangeSession(exchangeCode, cliState, userID, username)
	createdKey := validAPIKey(userID)

	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			if arg.ExchangeCode.String != exchangeCode {
				t.Errorf("ExchangeCLISession: code mismatch: got %q, want %q", arg.ExchangeCode.String, exchangeCode)
			}
			if arg.CliState != cliState {
				t.Errorf("ExchangeCLISession: state mismatch: got %q, want %q", arg.CliState, cliState)
			}
			return session, nil
		},
		createAPIKey: func(_ context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error) {
			// Verify the key is labelled for the CLI and associated with the right user.
			if arg.Label.String != "peasant-cli" {
				t.Errorf("CreateAPIKey: label: got %q, want %q", arg.Label.String, "peasant-cli")
			}
			if arg.UserID != pgUUIDFrom(userID) {
				t.Errorf("CreateAPIKey: userID mismatch")
			}
			return createdKey, nil
		},
	}

	h := newTestHandler(q, nil)
	w := postCLIExchange(t, h, exchangeCode, cliState)

	if w.Code != http.StatusOK {
		t.Fatalf("status: got %d, want %d (body: %s)", w.Code, http.StatusOK, w.Body.String())
	}

	var resp CLIExchangeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	// APIKey must be non-empty and contain a plaintext key (not a hash).
	if resp.APIKey == "" {
		t.Error("APIKey in response is empty")
	}
	if resp.UserID != userID.String() {
		t.Errorf("UserID: got %q, want %q", resp.UserID, userID.String())
	}
	if resp.Username != username {
		t.Errorf("Username: got %q, want %q", resp.Username, username)
	}
	if resp.KeyID == "" {
		t.Error("KeyID in response is empty")
	}
}

// TestCLIExchange_InvalidCode checks that a non-existent code returns 401.
// This simulates ExchangeCLISession returning an error (no row found).
func TestCLIExchange_InvalidCode(t *testing.T) {
	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			return sqlc.CliAuthSession{}, errors.New("no rows")
		},
	}

	h := newTestHandler(q, nil)
	w := postCLIExchange(t, h, "bad-code", "some-state")

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

// TestCLIExchange_AlreadyExchanged simulates a second exchange attempt.
// The DB UPDATE … WHERE exchanged_at IS NULL will find no rows on the
// second call, so ExchangeCLISession returns an error — same 401 path.
func TestCLIExchange_AlreadyExchanged(t *testing.T) {
	callCount := 0
	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			callCount++
			// Simulate: first call succeeds (setup), second call fails
			// because exchanged_at is now set.
			if callCount > 1 {
				return sqlc.CliAuthSession{}, errors.New("no rows: session already exchanged")
			}
			// Should not reach here during the actual test request.
			return sqlc.CliAuthSession{}, errors.New("unexpected call")
		},
	}

	h := newTestHandler(q, nil)
	// Attempt exchange with any code — the mock always returns error.
	w := postCLIExchange(t, h, "some-code", "some-state")

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

// TestCLIExchange_ExpiredSession simulates an expired session (>5 min old).
// The DB UPDATE … WHERE created_at > now() - interval '5 minutes' will
// find no rows, so ExchangeCLISession returns an error.
func TestCLIExchange_ExpiredSession(t *testing.T) {
	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			return sqlc.CliAuthSession{}, errors.New("no rows: session expired")
		},
	}

	h := newTestHandler(q, nil)
	w := postCLIExchange(t, h, "expired-code", "some-state")

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

// TestCLIExchange_MismatchedState verifies that when the DB returns a session
// whose ExchangeCode does NOT match the supplied code (mismatched state leads
// to a different row being returned), the constant-time compare rejects it.
//
// In practice the SQL query filters on cli_state too, so this also covers the
// case where an attacker supplies a valid code but wrong state.
func TestCLIExchange_MismatchedState(t *testing.T) {
	const realCode = "real-exchange-code-padded-to-32ch"
	const suppliedCode = "attacker-supplied-code-different!"

	// The DB returns no row when the state doesn't match, so we simulate
	// ExchangeCLISession failing (which is what happens when cli_state mismatches).
	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			// The SQL WHERE clause includes cli_state = $2, so a wrong state
			// yields no row.
			return sqlc.CliAuthSession{}, errors.New("no rows: state mismatch")
		},
	}

	h := newTestHandler(q, nil)
	w := postCLIExchange(t, h, suppliedCode, "wrong-state")

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

// TestCLIExchange_ConstantTimeCompare verifies that even when ExchangeCLISession
// succeeds (returning a session), if the returned exchange_code does not byte-
// for-byte match the supplied code the handler rejects the request with 401.
//
// This covers the in-process constant-time guard:
//
//	subtle.ConstantTimeCompare([]byte(session.ExchangeCode.String), []byte(req.Code)) != 1
func TestCLIExchange_ConstantTimeCompare(t *testing.T) {
	const suppliedCode = "attacker-code-aaaaaaaaaaaaaaaa"
	// The DB returns a session whose exchange_code differs from the supplied one.
	// This could happen if, hypothetically, the DB query were somehow confused.
	// The in-process ConstantTimeCompare is the final defence.
	userID := uuid.New()

	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			// Return a session with a DIFFERENT exchange_code than what was supplied.
			return sqlc.CliAuthSession{
				ID:           pgUUIDFrom(uuid.New()),
				OauthState:   "some-oauth-state",
				CliPort:      9999,
				CliState:     arg.CliState,
				ExchangeCode: pgText("legitimate-code-bbbbbbbbbbbbbbbb"),
				UserID:       pgUUIDFrom(userID),
				Username:     pgText("victim"),
			}, nil
		},
	}

	h := newTestHandler(q, nil)
	w := postCLIExchange(t, h, suppliedCode, "some-state")

	// The handler must reject this even though the DB row was found,
	// because the codes differ.
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d — constant-time compare should have rejected mismatched code",
			w.Code, http.StatusUnauthorized)
	}
}

// TestCLIExchange_CreateAPIKeyFailure verifies that a DB error during API key
// creation returns 500 rather than leaking a partial response.
func TestCLIExchange_CreateAPIKeyFailure(t *testing.T) {
	const exchangeCode = "good-code-aaaaaaaaaaaaaaaaaaaaaa"
	const cliState = "state-xyz"
	userID := uuid.New()

	session := validExchangeSession(exchangeCode, cliState, userID, "someuser")

	q := &mockQuerier{
		exchangeCLISession: func(_ context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
			return session, nil
		},
		createAPIKey: func(_ context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error) {
			return sqlc.ApiKey{}, errors.New("db: connection reset")
		},
	}

	h := newTestHandler(q, nil)
	w := postCLIExchange(t, h, exchangeCode, cliState)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusInternalServerError)
	}
}

// TestCLIExchange_InvalidRequestBody verifies that a malformed JSON body
// yields 400 rather than a panic.
func TestCLIExchange_InvalidRequestBody(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)

	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/cli/exchange",
		bytes.NewBufferString("{not valid json"))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	h.CLIExchange(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
}

// ----------------------------------------------------------------------------
// Pull request prompt-attachment lifecycle. These default to the empty result;
// the lifecycle's own behaviour is proven against a real database, so the mock
// only has to satisfy the interface.
// ----------------------------------------------------------------------------

func (m *mockQuerier) ListOwnerTranscriptsForMatching(ctx context.Context, ownerID pgtype.UUID) ([]sqlc.ListOwnerTranscriptsForMatchingRow, error) {
	return nil, nil
}

func (m *mockQuerier) CreatePullRequestAttachment(ctx context.Context, arg sqlc.CreatePullRequestAttachmentParams) (sqlc.PullRequestAttachment, error) {
	return sqlc.PullRequestAttachment{}, nil
}

func (m *mockQuerier) GetPullRequestAttachment(ctx context.Context, id pgtype.UUID) (sqlc.PullRequestAttachment, error) {
	return sqlc.PullRequestAttachment{}, nil
}

func (m *mockQuerier) GetPullRequestAttachmentForPull(ctx context.Context, arg sqlc.GetPullRequestAttachmentForPullParams) (sqlc.PullRequestAttachment, error) {
	return sqlc.PullRequestAttachment{}, nil
}

func (m *mockQuerier) UpdatePullRequestAttachmentState(ctx context.Context, arg sqlc.UpdatePullRequestAttachmentStateParams) (sqlc.PullRequestAttachment, error) {
	return sqlc.PullRequestAttachment{}, nil
}

func (m *mockQuerier) AttachPullRequestTranscript(ctx context.Context, arg sqlc.AttachPullRequestTranscriptParams) error {
	return nil
}

func (m *mockQuerier) ListPullRequestAttachmentTranscripts(ctx context.Context, attachmentID pgtype.UUID) ([]sqlc.PullRequestAttachmentTranscript, error) {
	return nil, nil
}

func (m *mockQuerier) ListAttachmentsBindingTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.PullRequestAttachment, error) {
	if m.listAttachmentsBindingTranscript != nil {
		return m.listAttachmentsBindingTranscript(ctx, transcriptID)
	}
	return nil, nil
}

func (m *mockQuerier) ListPullRequestAttachmentTranscriptSummaries(ctx context.Context, attachmentID pgtype.UUID) ([]sqlc.ListPullRequestAttachmentTranscriptSummariesRow, error) {
	return nil, nil
}

func (m *mockQuerier) DeletePullRequestAttachmentTranscripts(ctx context.Context, attachmentID pgtype.UUID) error {
	return nil
}

func (m *mockQuerier) SetPullRequestAttachmentArtifacts(ctx context.Context, arg sqlc.SetPullRequestAttachmentArtifactsParams) error {
	return nil
}

func (m *mockQuerier) ListAuthorWaitingPromptRequests(ctx context.Context, authorID pgtype.UUID) ([]sqlc.PullRequestAttachment, error) {
	return nil, nil
}

func (m *mockQuerier) UpdateUserAttachSettings(ctx context.Context, arg sqlc.UpdateUserAttachSettingsParams) (sqlc.User, error) {
	if m.updateUserAttachSettings != nil {
		return m.updateUserAttachSettings(ctx, arg)
	}
	return sqlc.User{}, nil
}

func (m *mockQuerier) GetCollectiveRepositoryByRepo(ctx context.Context, arg sqlc.GetCollectiveRepositoryByRepoParams) (sqlc.CollectiveRepository, error) {
	return sqlc.CollectiveRepository{}, nil
}

func (m *mockQuerier) GetPullRequestAttachmentTranscript(ctx context.Context, arg sqlc.GetPullRequestAttachmentTranscriptParams) (sqlc.PullRequestAttachmentTranscript, error) {
	return sqlc.PullRequestAttachmentTranscript{}, nil
}

func (m *mockQuerier) DeletePullRequestAttachmentTranscript(ctx context.Context, arg sqlc.DeletePullRequestAttachmentTranscriptParams) error {
	return nil
}

func (m *mockQuerier) ListAuthorAttachmentsForRepo(ctx context.Context, arg sqlc.ListAuthorAttachmentsForRepoParams) ([]sqlc.PullRequestAttachment, error) {
	return nil, nil
}

func (m *mockQuerier) SetPullRequestAttachmentRequester(ctx context.Context, arg sqlc.SetPullRequestAttachmentRequesterParams) (sqlc.PullRequestAttachment, error) {
	return sqlc.PullRequestAttachment{}, nil
}

func (m *mockQuerier) GetUserByProviderIdentity(ctx context.Context, arg sqlc.GetUserByProviderIdentityParams) (sqlc.User, error) {
	if m.getUserByProviderIdentity != nil {
		return m.getUserByProviderIdentity(ctx, arg)
	}
	return sqlc.User{}, nil
}

func (m *mockQuerier) ListPullRequestCandidatesByTranscripts(ctx context.Context, arg sqlc.ListPullRequestCandidatesByTranscriptsParams) ([]sqlc.ListPullRequestCandidatesByTranscriptsRow, error) {
	if m.listPullRequestCandidatesByTranscripts != nil {
		return m.listPullRequestCandidatesByTranscripts(ctx, arg)
	}
	return []sqlc.ListPullRequestCandidatesByTranscriptsRow{}, nil
}

func (m *mockQuerier) ListAttachedPullRequestCandidatesByOwner(ctx context.Context, arg sqlc.ListAttachedPullRequestCandidatesByOwnerParams) ([]sqlc.ListAttachedPullRequestCandidatesByOwnerRow, error) {
	if m.listAttachedPullRequestCandidatesByOwner != nil {
		return m.listAttachedPullRequestCandidatesByOwner(ctx, arg)
	}
	return []sqlc.ListAttachedPullRequestCandidatesByOwnerRow{}, nil
}

func (m *mockQuerier) ListAttachedPullRequestCandidatesByGroup(ctx context.Context, arg sqlc.ListAttachedPullRequestCandidatesByGroupParams) ([]sqlc.ListAttachedPullRequestCandidatesByGroupRow, error) {
	if m.listAttachedPullRequestCandidatesByGroup != nil {
		return m.listAttachedPullRequestCandidatesByGroup(ctx, arg)
	}
	return []sqlc.ListAttachedPullRequestCandidatesByGroupRow{}, nil
}

func (m *mockQuerier) ListCollectiveSharedRemotes(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListCollectiveSharedRemotesRow, error) {
	if m.listCollectiveSharedRemotes != nil {
		return m.listCollectiveSharedRemotes(ctx, groupID)
	}
	return []sqlc.ListCollectiveSharedRemotesRow{}, nil
}

func (m *mockQuerier) GetOwnerTranscriptTotals(ctx context.Context, ownerID pgtype.UUID) (sqlc.GetOwnerTranscriptTotalsRow, error) {
	if m.getOwnerTranscriptTotals != nil {
		return m.getOwnerTranscriptTotals(ctx, ownerID)
	}
	panic("GetOwnerTranscriptTotals: not stubbed")
}

func (m *mockQuerier) ListTranscriptsByOwnerLocalIDs(ctx context.Context, arg sqlc.ListTranscriptsByOwnerLocalIDsParams) ([]sqlc.ListTranscriptsByOwnerLocalIDsRow, error) {
	return []sqlc.ListTranscriptsByOwnerLocalIDsRow{}, nil
}

func (m *mockQuerier) ListReadableTranscriptIDs(ctx context.Context, arg sqlc.ListReadableTranscriptIDsParams) ([]pgtype.UUID, error) {
	return []pgtype.UUID{}, nil
}

func (m *mockQuerier) ListTranscriptsCollectivesForViewer(ctx context.Context, arg sqlc.ListTranscriptsCollectivesForViewerParams) ([]sqlc.ListTranscriptsCollectivesForViewerRow, error) {
	return []sqlc.ListTranscriptsCollectivesForViewerRow{}, nil
}

func (m *mockQuerier) ListOwnersMatchingRepositoryFilter(ctx context.Context, arg sqlc.ListOwnersMatchingRepositoryFilterParams) ([]pgtype.UUID, error) {
	return []pgtype.UUID{}, nil
}

func (m *mockQuerier) ListUserIDsWithVisibleOrg(ctx context.Context, orgLogin string) ([]pgtype.UUID, error) {
	return []pgtype.UUID{}, nil
}

// ListPublicOwnersForViewer answers from the user stubs a test already set:
// a stubbed person is visible when discoverable or when they are the viewer.
// The collective-owner arm of the rule is SQL and is proven by integration
// tests against PostgreSQL, not by this mock.
func (m *mockQuerier) ListPublicOwnersForViewer(ctx context.Context, arg sqlc.ListPublicOwnersForViewerParams) ([]sqlc.ListPublicOwnersForViewerRow, error) {
	if m.listPublicOwnersForViewer != nil {
		return m.listPublicOwnersForViewer(ctx, arg)
	}
	var users []sqlc.User
	switch {
	case m.listUsersByIDs != nil:
		found, err := m.listUsersByIDs(ctx, arg.PersonIds)
		if err != nil {
			return nil, err
		}
		users = found
	case m.getUserByID != nil:
		for _, id := range arg.PersonIds {
			user, err := m.getUserByID(ctx, id)
			if err != nil {
				continue
			}
			users = append(users, user)
		}
	}
	if users == nil && arg.ViewerID.Valid {
		// With no user stubs, the viewer's own account still exists, as it
		// does for any signed-in caller, and the viewer always sees it.
		for _, id := range arg.PersonIds {
			if id == arg.ViewerID {
				users = append(users, sqlc.User{ID: id, GithubUsername: "mock-viewer"})
			}
		}
	}
	rows := []sqlc.ListPublicOwnersForViewerRow{}
	for _, user := range users {
		rows = append(rows, sqlc.ListPublicOwnersForViewerRow{
			ID: user.ID, GithubUsername: user.GithubUsername, DisplayName: user.DisplayName, AvatarUrl: user.AvatarUrl,
			ProfileVisible: user.IsDiscoverable || (arg.ViewerID.Valid && user.ID == arg.ViewerID),
		})
	}
	return rows, nil
}

func (m *mockQuerier) ListTagsByTranscriptIDs(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListTagsByTranscriptIDsRow, error) {
	if m.listTagsByTranscriptIDs != nil {
		return m.listTagsByTranscriptIDs(ctx, transcriptIds)
	}
	return []sqlc.ListTagsByTranscriptIDsRow{}, nil
}

func (m *mockQuerier) ListAttachmentsForCollectiveGrants(ctx context.Context, groupID pgtype.UUID) ([]sqlc.PullRequestAttachment, error) {
	return nil, nil
}

func (m *mockQuerier) ListAttachmentsContainingTranscripts(ctx context.Context, arg sqlc.ListAttachmentsContainingTranscriptsParams) ([]sqlc.PullRequestAttachment, error) {
	return nil, nil
}

func (m *mockQuerier) ListOwnedSubagentTranscripts(ctx context.Context, arg sqlc.ListOwnedSubagentTranscriptsParams) ([]sqlc.ListOwnedSubagentTranscriptsRow, error) {
	if m.listOwnedSubagentTranscripts != nil {
		return m.listOwnedSubagentTranscripts(ctx, arg)
	}
	return nil, nil
}

func (m *mockQuerier) LockPullRequestAttachmentArtifacts(ctx context.Context, id pgtype.UUID) (sqlc.PullRequestAttachment, error) {
	return m.GetPullRequestAttachment(ctx, id)
}
func (m *mockQuerier) ListLiveOwnedDigestTranscripts(context.Context, sqlc.ListLiveOwnedDigestTranscriptsParams) ([]pgtype.UUID, error) {
	return nil, nil
}
