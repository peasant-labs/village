package handler

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// Querier is the database access interface used by all handlers.
// It is satisfied by *sqlc.Queries and can be mocked in tests.
// Only methods that are actually called from handler files are listed here.
type Querier interface {
	IssueGitHubOrgSyncGeneration(context.Context, pgtype.UUID) (int64, error)
	GetGitHubOrgSyncGenerationForUpdate(context.Context, pgtype.UUID) (int64, error)
	DeleteUserOrgsOutsideSnapshot(context.Context, sqlc.DeleteUserOrgsOutsideSnapshotParams) error
	// CLI auth session methods
	InsertCLISession(ctx context.Context, arg sqlc.InsertCLISessionParams) (pgtype.UUID, error)
	GetCLISessionByState(ctx context.Context, oauthState string) (sqlc.CliAuthSession, error)
	UpdateCLISessionWithCode(ctx context.Context, arg sqlc.UpdateCLISessionWithCodeParams) error
	ExchangeCLISession(ctx context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error)

	// User methods
	UpsertUser(ctx context.Context, arg sqlc.UpsertUserParams) (sqlc.User, error)
	UpsertUserByProvider(ctx context.Context, arg sqlc.UpsertUserByProviderParams) (sqlc.User, error)
	GetUserByID(ctx context.Context, id pgtype.UUID) (sqlc.User, error)
	ListOwnersMatchingRepositoryFilter(ctx context.Context, arg sqlc.ListOwnersMatchingRepositoryFilterParams) ([]pgtype.UUID, error)
	ListUserIDsWithVisibleOrg(ctx context.Context, orgLogin string) ([]pgtype.UUID, error)
	ListTranscriptsByOwnerLocalIDs(ctx context.Context, arg sqlc.ListTranscriptsByOwnerLocalIDsParams) ([]sqlc.ListTranscriptsByOwnerLocalIDsRow, error)
	ListPublicOwnersForViewer(ctx context.Context, arg sqlc.ListPublicOwnersForViewerParams) ([]sqlc.ListPublicOwnersForViewerRow, error)
	GetUserByUsername(ctx context.Context, githubUsername string) (sqlc.User, error)
	SetUsername(ctx context.Context, arg sqlc.SetUsernameParams) (sqlc.User, error)
	ConfirmOwnHandle(ctx context.Context, arg sqlc.ConfirmOwnHandleParams) (sqlc.User, error)
	DeleteUser(ctx context.Context, id pgtype.UUID) error

	// Transcript upload methods (a publish sent in parts)
	LockUploadOwner(ctx context.Context, ownerID pgtype.UUID) (pgtype.UUID, error)
	LockPublishOwner(ctx context.Context, ownerID pgtype.UUID) error
	LockOwnerPublishes(ctx context.Context, ownerID pgtype.UUID) error
	SumOpenTranscriptUploads(ctx context.Context, arg sqlc.SumOpenTranscriptUploadsParams) (sqlc.SumOpenTranscriptUploadsRow, error)
	CreateTranscriptUpload(ctx context.Context, arg sqlc.CreateTranscriptUploadParams) (pgtype.UUID, error)
	GetOpenTranscriptUpload(ctx context.Context, arg sqlc.GetOpenTranscriptUploadParams) (sqlc.TranscriptUpload, error)
	LockOpenTranscriptUpload(ctx context.Context, arg sqlc.LockOpenTranscriptUploadParams) (pgtype.UUID, error)
	EndTranscriptUpload(ctx context.Context, arg sqlc.EndTranscriptUploadParams) (int64, error)
	CreateTranscriptUploadPart(ctx context.Context, arg sqlc.CreateTranscriptUploadPartParams) (int64, error)
	ReplaceStoredTranscriptUploadPart(ctx context.Context, arg sqlc.ReplaceStoredTranscriptUploadPartParams) ([]sqlc.TranscriptUploadPart, error)
	MarkTranscriptUploadPartStored(ctx context.Context, objectKey string) (int64, error)
	ListStoredTranscriptUploadParts(ctx context.Context, uploadID pgtype.UUID) ([]sqlc.TranscriptUploadPart, error)
	DeleteTranscriptUploadPart(ctx context.Context, objectKey string) error
	ListEndedTranscriptUploads(ctx context.Context, arg sqlc.ListEndedTranscriptUploadsParams) ([]pgtype.UUID, error)
	ListUnstoredTranscriptUploadParts(ctx context.Context, arg sqlc.ListUnstoredTranscriptUploadPartsParams) ([]sqlc.TranscriptUploadPart, error)
	ListRemovableTranscriptUploadParts(ctx context.Context, arg sqlc.ListRemovableTranscriptUploadPartsParams) ([]sqlc.TranscriptUploadPart, error)
	DeleteEmptyTranscriptUpload(ctx context.Context, id pgtype.UUID) error
	UpdateUserDiscoverable(ctx context.Context, arg sqlc.UpdateUserDiscoverableParams) (sqlc.User, error)

	// API key methods
	CreateAPIKey(ctx context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error)
	GetAPIKeyByHash(ctx context.Context, keyHash string) (sqlc.GetAPIKeyByHashRow, error)
	ListUserAPIKeys(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserAPIKeysRow, error)
	RevokeAPIKey(ctx context.Context, arg sqlc.RevokeAPIKeyParams) error
	TouchAPIKeyLastUsed(ctx context.Context, id pgtype.UUID) error

	// Transcript methods
	CreateTranscript(ctx context.Context, arg sqlc.CreateTranscriptParams) (sqlc.Transcript, error)
	GetTranscriptByID(ctx context.Context, id pgtype.UUID) (sqlc.Transcript, error)
	GetLatestRetractionVisibility(ctx context.Context, id pgtype.UUID) (string, error)
	ListRetractionAudiences(ctx context.Context, id pgtype.UUID) ([]pgtype.UUID, error)
	GetTranscriptByIDForUpdate(ctx context.Context, id pgtype.UUID) (sqlc.Transcript, error)
	GetOwnerTranscriptTotals(ctx context.Context, ownerID pgtype.UUID) (sqlc.GetOwnerTranscriptTotalsRow, error)
	GetTranscriptGovernanceForUpdate(ctx context.Context, id pgtype.UUID) (sqlc.GetTranscriptGovernanceForUpdateRow, error)
	GetTranscriptIDByOwnerAndLocalID(ctx context.Context, arg sqlc.GetTranscriptIDByOwnerAndLocalIDParams) (pgtype.UUID, error)
	UpdateTranscriptByOwnerAndLocalID(ctx context.Context, arg sqlc.UpdateTranscriptByOwnerAndLocalIDParams) (sqlc.Transcript, error)
	UpdateTranscriptMetadata(ctx context.Context, arg sqlc.UpdateTranscriptMetadataParams) (sqlc.Transcript, error)
	DeleteTranscript(ctx context.Context, id pgtype.UUID) error
	ListOwnedSubagentTranscripts(ctx context.Context, arg sqlc.ListOwnedSubagentTranscriptsParams) ([]sqlc.ListOwnedSubagentTranscriptsRow, error)
	ListOwnerProjectIdentities(ctx context.Context, arg sqlc.ListOwnerProjectIdentitiesParams) ([]sqlc.ListOwnerProjectIdentitiesRow, error)
	CountOwnerTranscriptsInProject(ctx context.Context, arg sqlc.CountOwnerTranscriptsInProjectParams) (int64, error)
	ListProjectTranscriptsForViewer(ctx context.Context, arg sqlc.ListProjectTranscriptsForViewerParams) ([]sqlc.Transcript, error)
	ListOwnerProjectShareCandidates(ctx context.Context, arg sqlc.ListOwnerProjectShareCandidatesParams) ([]sqlc.ListOwnerProjectShareCandidatesRow, error)
	ListOwnerContributableTranscripts(ctx context.Context, arg sqlc.ListOwnerContributableTranscriptsParams) ([]sqlc.ListOwnerContributableTranscriptsRow, error)

	// Owner corrections to derived, published metadata
	UpsertOwnerOverride(ctx context.Context, arg sqlc.UpsertOwnerOverrideParams) (sqlc.OwnerOverride, error)
	DeleteOwnerOverride(ctx context.Context, arg sqlc.DeleteOwnerOverrideParams) (int64, error)
	GetOwnerOverride(ctx context.Context, arg sqlc.GetOwnerOverrideParams) (sqlc.OwnerOverride, error)
	ListTranscriptAssociationsByOwnerAndIDs(ctx context.Context, arg sqlc.ListTranscriptAssociationsByOwnerAndIDsParams) ([]sqlc.TranscriptAssociation, error)
	ListTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashes(ctx context.Context, arg sqlc.ListTranscriptAssociationsByOwnerTranscriptAndObservedCommitHashesParams) ([]sqlc.TranscriptAssociation, error)
	InsertTranscriptAssociations(ctx context.Context, arg sqlc.InsertTranscriptAssociationsParams) error
	ListTranscriptAssociationIDsByOwner(ctx context.Context, arg sqlc.ListTranscriptAssociationIDsByOwnerParams) ([]string, error)
	ListTranscriptAssociationsByTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.TranscriptAssociation, error)
	SetAcceptedRequestOperationFingerprint(ctx context.Context, arg sqlc.SetAcceptedRequestOperationFingerprintParams) error

	// Pull data: served-blob content hash, pullable listings, and approved-share
	// membership for the canPullTranscript policy.
	SetTranscriptContentHash(ctx context.Context, arg sqlc.SetTranscriptContentHashParams) error
	ListPullableTranscripts(ctx context.Context, arg sqlc.ListPullableTranscriptsParams) ([]sqlc.ListPullableTranscriptsRow, error)
	ListPullableTranscriptsInCollective(ctx context.Context, arg sqlc.ListPullableTranscriptsInCollectiveParams) ([]sqlc.ListPullableTranscriptsInCollectiveRow, error)
	ListPullableTranscriptsByIDs(ctx context.Context, arg sqlc.ListPullableTranscriptsByIDsParams) ([]sqlc.ListPullableTranscriptsByIDsRow, error)
	CountPullableTranscripts(ctx context.Context, userID pgtype.UUID) (int64, error)
	CountPullableTranscriptsInCollective(ctx context.Context, arg sqlc.CountPullableTranscriptsInCollectiveParams) (int64, error)
	CountTranscriptAnnotations(ctx context.Context, transcriptID pgtype.UUID) (int64, error)
	CompareAndSwapContentIdentity(ctx context.Context, arg sqlc.CompareAndSwapContentIdentityParams) (int64, error)
	CompareAndSwapTranscriptBlob(ctx context.Context, arg sqlc.CompareAndSwapTranscriptBlobParams) (sqlc.Transcript, error)
	CompareAndSwapWrappedDataKey(ctx context.Context, arg sqlc.CompareAndSwapWrappedDataKeyParams) (int64, error)
	DeleteTranscriptReturningDescriptor(ctx context.Context, id pgtype.UUID) (sqlc.DeleteTranscriptReturningDescriptorRow, error)
	SetTranscriptPublishMetadataObject(ctx context.Context, arg sqlc.SetTranscriptPublishMetadataObjectParams) error
	ReplaceTranscriptPublishMetadataObject(ctx context.Context, arg sqlc.ReplaceTranscriptPublishMetadataObjectParams) (int64, error)
	RecordTranscriptContentRewrite(ctx context.Context, arg sqlc.RecordTranscriptContentRewriteParams) error
	ListTranscriptDescriptorsForRewrap(ctx context.Context, arg sqlc.ListTranscriptDescriptorsForRewrapParams) ([]sqlc.ListTranscriptDescriptorsForRewrapRow, error)
	ListTranscriptShareReadFacts(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptShareReadFactsRow, error)
	ListCollectiveReadSettings(ctx context.Context, groupIds []pgtype.UUID) ([]sqlc.ListCollectiveReadSettingsRow, error)
	ListViewerCollectiveRoles(ctx context.Context, arg sqlc.ListViewerCollectiveRolesParams) ([]sqlc.ListViewerCollectiveRolesRow, error)
	ListApprovedShareReadFactsForViewer(ctx context.Context, arg sqlc.ListApprovedShareReadFactsForViewerParams) ([]sqlc.ListApprovedShareReadFactsForViewerRow, error)

	// Transcript integrity methods
	InsertIntegrityResult(ctx context.Context, arg sqlc.InsertIntegrityResultParams) error
	HasOpenIntegrityFlag(ctx context.Context, transcriptID pgtype.UUID) (bool, error)
	ServedIntegrityForContent(ctx context.Context, arg sqlc.ServedIntegrityForContentParams) (sqlc.ServedIntegrityForContentRow, error)
	RecordIntegrityTombstone(ctx context.Context, transcriptID pgtype.UUID) error
	InheritIntegrityTombstone(ctx context.Context, arg sqlc.InheritIntegrityTombstoneParams) error
	ListIntegrityCandidates(ctx context.Context, arg sqlc.ListIntegrityCandidatesParams) ([]sqlc.Transcript, error)
	IsInIntegrityCheckedSet(ctx context.Context, id pgtype.UUID) (bool, error)
	ClaimIntegrityAttempt(ctx context.Context, arg sqlc.ClaimIntegrityAttemptParams) (int32, error)
	CompleteIntegrityAttempt(ctx context.Context, arg sqlc.CompleteIntegrityAttemptParams) error
	ReleaseIntegrityAttempt(ctx context.Context, arg sqlc.ReleaseIntegrityAttemptParams) error
	IsLegacyLineageContent(ctx context.Context, arg sqlc.IsLegacyLineageContentParams) (bool, error)

	// Transcript commit methods
	InsertTranscriptCommits(ctx context.Context, arg sqlc.InsertTranscriptCommitsParams) error
	DeleteTranscriptCommits(ctx context.Context, transcriptID pgtype.UUID) error
	ListTranscriptCommits(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.TranscriptCommit, error)
	ListTranscriptCommitsForTranscripts(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.TranscriptCommit, error)

	// Tag methods
	GetOrCreateTag(ctx context.Context, name string) (sqlc.Tag, error)
	GetTranscriptTags(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.Tag, error)
	ListTagsByTranscriptIDs(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListTagsByTranscriptIDsRow, error)
	LinkTranscriptTag(ctx context.Context, arg sqlc.LinkTranscriptTagParams) error
	UnlinkTranscriptTags(ctx context.Context, transcriptID pgtype.UUID) error
	ListTags(ctx context.Context) ([]sqlc.ListTagsRow, error)
	ListPopularTags(ctx context.Context, limit int32) ([]sqlc.ListPopularTagsRow, error)

	// Group methods
	CreateGroup(ctx context.Context, arg sqlc.CreateGroupParams) (sqlc.Group, error)
	GetGroupByID(ctx context.Context, id pgtype.UUID) (sqlc.Group, error)
	GetGroupByIDForShare(ctx context.Context, id pgtype.UUID) (sqlc.Group, error)
	UpdateGroup(ctx context.Context, arg sqlc.UpdateGroupParams) (sqlc.Group, error)
	DeleteGroup(ctx context.Context, id pgtype.UUID) error
	ListUserGroups(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserGroupsRow, error)
	ListVisibleGroups(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListVisibleGroupsRow, error)
	ListAllGroups(ctx context.Context) ([]sqlc.ListAllGroupsRow, error)
	SearchCollectives(ctx context.Context, arg sqlc.SearchCollectivesParams) ([]sqlc.SearchCollectivesRow, error)
	ListCollectivesByGitHubOrg(ctx context.Context, arg sqlc.ListCollectivesByGitHubOrgParams) ([]sqlc.ListCollectivesByGitHubOrgRow, error)
	ListOwnerCollectiveContributions(ctx context.Context, ownerID pgtype.UUID) ([]sqlc.ListOwnerCollectiveContributionsRow, error)
	ListOwnerCollectiveSubmissions(ctx context.Context, arg sqlc.ListOwnerCollectiveSubmissionsParams) ([]sqlc.ListOwnerCollectiveSubmissionsRow, error)
	ListProjectCollectiveRollup(ctx context.Context, arg sqlc.ListProjectCollectiveRollupParams) ([]sqlc.ListProjectCollectiveRollupRow, error)
	ListReadableTranscriptIDs(ctx context.Context, arg sqlc.ListReadableTranscriptIDsParams) ([]pgtype.UUID, error)
	ListTranscriptsCollectivesForViewer(ctx context.Context, arg sqlc.ListTranscriptsCollectivesForViewerParams) ([]sqlc.ListTranscriptsCollectivesForViewerRow, error)
	ListTranscriptCollectivesForViewer(ctx context.Context, arg sqlc.ListTranscriptCollectivesForViewerParams) ([]sqlc.ListTranscriptCollectivesForViewerRow, error)
	AddGroupCreator(ctx context.Context, arg sqlc.AddGroupCreatorParams) error
	JoinGroupSelf(ctx context.Context, arg sqlc.JoinGroupSelfParams) error
	AcceptInvitationMembership(ctx context.Context, arg sqlc.AcceptInvitationMembershipParams) (string, error)

	// Collective invitations
	GetOpenGroupInvitationByUsername(ctx context.Context, arg sqlc.GetOpenGroupInvitationByUsernameParams) (sqlc.CollectiveInvitation, error)
	DeleteExpiredGroupInvitationByUsername(ctx context.Context, arg sqlc.DeleteExpiredGroupInvitationByUsernameParams) error
	RelinkGroupInvitation(ctx context.Context, arg sqlc.RelinkGroupInvitationParams) error
	CountOpenGroupInvitations(ctx context.Context, groupID pgtype.UUID) (int32, error)
	CreateGroupInvitation(ctx context.Context, arg sqlc.CreateGroupInvitationParams) (sqlc.CollectiveInvitation, error)
	ListGroupInvitations(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListGroupInvitationsRow, error)
	RevokeGroupInvitation(ctx context.Context, arg sqlc.RevokeGroupInvitationParams) (int64, error)
	ListMyInvitations(ctx context.Context, inviteeID pgtype.UUID) ([]sqlc.ListMyInvitationsRow, error)
	GetMyPendingInvitation(ctx context.Context, arg sqlc.GetMyPendingInvitationParams) (sqlc.CollectiveInvitation, error)
	GetMyPendingInvitationForUpdate(ctx context.Context, arg sqlc.GetMyPendingInvitationForUpdateParams) (sqlc.CollectiveInvitation, error)
	DeleteInvitation(ctx context.Context, id pgtype.UUID) error
	DeclineMyInvitation(ctx context.Context, arg sqlc.DeclineMyInvitationParams) (int64, error)

	// Daily limits
	TakeDailyQuota(ctx context.Context, arg sqlc.TakeDailyQuotaParams) (int32, error)
	DeleteStaleDailyQuotas(ctx context.Context) error

	// Notification email
	GetNotificationEmail(ctx context.Context, userID pgtype.UUID) (sqlc.UserNotificationEmail, error)
	SetNotificationEmail(ctx context.Context, arg sqlc.SetNotificationEmailParams) (sqlc.UserNotificationEmail, error)
	VerifyNotificationEmail(ctx context.Context, arg sqlc.VerifyNotificationEmailParams) (sqlc.UserNotificationEmail, error)
	RemoveNotificationEmail(ctx context.Context, userID pgtype.UUID) error
	SetEmailInvitations(ctx context.Context, arg sqlc.SetEmailInvitationsParams) (sqlc.UserNotificationEmail, error)
	UnsubscribeInvitationEmails(ctx context.Context, userID pgtype.UUID) error
	GetInvitationEmailRecipient(ctx context.Context, userID pgtype.UUID) (string, error)
	RemoveGroupMember(ctx context.Context, arg sqlc.RemoveGroupMemberParams) error
	GetGroupMember(ctx context.Context, arg sqlc.GetGroupMemberParams) (sqlc.GroupMember, error)
	GetGroupMemberForShare(ctx context.Context, arg sqlc.GetGroupMemberForShareParams) (sqlc.GroupMember, error)
	ListGroupMembers(ctx context.Context, arg sqlc.ListGroupMembersParams) ([]sqlc.ListGroupMembersRow, error)
	ListGroupPendingMembers(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListGroupPendingMembersRow, error)
	UpdateMemberRole(ctx context.Context, arg sqlc.UpdateMemberRoleParams) error

	// Share methods
	GetLatestShareAttempt(ctx context.Context, arg sqlc.GetLatestShareAttemptParams) (sqlc.TranscriptShareAttempt, error)
	ListLiveShareAttemptsForGroup(ctx context.Context, arg sqlc.ListLiveShareAttemptsForGroupParams) ([]sqlc.ListLiveShareAttemptsForGroupRow, error)
	ListShareAttempts(ctx context.Context, arg sqlc.ListShareAttemptsParams) ([]sqlc.TranscriptShareAttempt, error)
	ListOwnerSelectionShareStates(ctx context.Context, arg sqlc.ListOwnerSelectionShareStatesParams) ([]sqlc.ListOwnerSelectionShareStatesRow, error)
	ShareTranscriptWithStatus(ctx context.Context, arg sqlc.ShareTranscriptWithStatusParams) error
	UnshareTranscript(ctx context.Context, arg sqlc.UnshareTranscriptParams) error
	TranscriptHasLiveShareAttempt(ctx context.Context, transcriptID pgtype.UUID) (bool, error)
	ListTranscriptShares(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptSharesRow, error)
	ListGroupTranscripts(ctx context.Context, arg sqlc.ListGroupTranscriptsParams) ([]sqlc.ListGroupTranscriptsRow, error)
	RemoveGroupTranscript(ctx context.Context, arg sqlc.RemoveGroupTranscriptParams) error
	ListSharesByTranscriptIDs(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListSharesByTranscriptIDsRow, error)
	ListPendingGroupShares(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListPendingGroupSharesRow, error)
	UpdateShareStatus(ctx context.Context, arg sqlc.UpdateShareStatusParams) (int64, error)
	BatchUpdateShareStatus(ctx context.Context, arg sqlc.BatchUpdateShareStatusParams) ([]pgtype.UUID, error)
	ListUserSharesInGroup(ctx context.Context, arg sqlc.ListUserSharesInGroupParams) ([]sqlc.ListUserSharesInGroupRow, error)
	RetractUserSharesInGroup(ctx context.Context, arg sqlc.RetractUserSharesInGroupParams) error
	ListGroupOwnersForTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]pgtype.UUID, error)
	ListSubmittedCollectiveOwnersForTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]pgtype.UUID, error)
	GetGroupTranscriptStats(ctx context.Context, arg sqlc.GetGroupTranscriptStatsParams) (sqlc.GetGroupTranscriptStatsRow, error)
	ListGroupModelBreakdown(ctx context.Context, arg sqlc.ListGroupModelBreakdownParams) ([]sqlc.ListGroupModelBreakdownRow, error)
	ListGroupContributors(ctx context.Context, arg sqlc.ListGroupContributorsParams) ([]sqlc.ListGroupContributorsRow, error)

	// GitHub org methods
	UpsertUserGitHubOrg(ctx context.Context, arg sqlc.UpsertUserGitHubOrgParams) error
	DeleteStaleUserOrgs(ctx context.Context, arg sqlc.DeleteStaleUserOrgsParams) error
	ListUserVisibleOrgs(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserVisibleOrgsRow, error)
	HasUserVisibleOrg(ctx context.Context, arg sqlc.HasUserVisibleOrgParams) (bool, error)
	ListUserAllOrgs(ctx context.Context, userID pgtype.UUID) ([]sqlc.ListUserAllOrgsRow, error)
	SetOrgVisibility(ctx context.Context, arg sqlc.SetOrgVisibilityParams) error
	GetUserVisibleOrgsByUsername(ctx context.Context, githubUsername string) ([]sqlc.GetUserVisibleOrgsByUsernameRow, error)
	ListVisibleOrgsByUserIDs(ctx context.Context, userIds []pgtype.UUID) ([]sqlc.ListVisibleOrgsByUserIDsRow, error)
	SearchOrgs(ctx context.Context, arg sqlc.SearchOrgsParams) ([]sqlc.SearchOrgsRow, error)
	GetOrgStats(ctx context.Context, login string) (sqlc.GetOrgStatsRow, error)
	ListOrgMembers(ctx context.Context, login string) ([]sqlc.ListOrgMembersRow, error)

	// Attestation methods
	CreateAttestation(ctx context.Context, arg sqlc.CreateAttestationParams) (sqlc.Attestation, error)
	DeleteAttestation(ctx context.Context, arg sqlc.DeleteAttestationParams) error
	ListTranscriptAttestations(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptAttestationsRow, error)
	ListAttestationsByTranscriptIDs(ctx context.Context, transcriptIds []pgtype.UUID) ([]sqlc.ListAttestationsByTranscriptIDsRow, error)

	// Annotation methods
	BulkUpsertAnnotations(ctx context.Context, arg sqlc.BulkUpsertAnnotationsParams) ([]sqlc.BulkUpsertAnnotationsRow, error)
	CreateManualAnnotation(ctx context.Context, arg sqlc.CreateManualAnnotationParams) (sqlc.Annotation, error)
	ListAnnotationsByTranscriptID(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.Annotation, error)
	ListAnnotationContentHashesByOwner(ctx context.Context, ownerID pgtype.UUID) ([]string, error)
	ListOwnerAnnotationHashesForTranscriptIDs(ctx context.Context, arg sqlc.ListOwnerAnnotationHashesForTranscriptIDsParams) ([]sqlc.ListOwnerAnnotationHashesForTranscriptIDsRow, error)
	DeleteAnnotationByContentHash(ctx context.Context, arg sqlc.DeleteAnnotationByContentHashParams) error

	// Collective repository / GitHub App methods
	SetGroupLinkedGitHubOrg(ctx context.Context, arg sqlc.SetGroupLinkedGitHubOrgParams) error
	UpsertGitHubAppInstallation(ctx context.Context, arg sqlc.UpsertGitHubAppInstallationParams) error
	GetGitHubAppInstallation(ctx context.Context, installationID int64) (sqlc.GithubAppInstallation, error)
	LinkCollectiveRepository(ctx context.Context, arg sqlc.LinkCollectiveRepositoryParams) (sqlc.CollectiveRepository, error)
	UnlinkCollectiveRepository(ctx context.Context, arg sqlc.UnlinkCollectiveRepositoryParams) (int64, error)
	ListCollectiveRepositories(ctx context.Context, groupID pgtype.UUID) ([]sqlc.CollectiveRepository, error)
	GetCollectiveRepository(ctx context.Context, arg sqlc.GetCollectiveRepositoryParams) (sqlc.CollectiveRepository, error)
	UpdateCollectiveRepositorySync(ctx context.Context, arg sqlc.UpdateCollectiveRepositorySyncParams) error
	UpsertRepositoryCommit(ctx context.Context, arg sqlc.UpsertRepositoryCommitParams) error
	ListRepositoryCommits(ctx context.Context, arg sqlc.ListRepositoryCommitsParams) ([]sqlc.RepositoryCommit, error)
	CountRepositoryCommits(ctx context.Context, arg sqlc.CountRepositoryCommitsParams) (int64, error)

	// GitHub webhook delivery ledger: record an attempt (with the payload a
	// resume needs) and record its outcome.
	RecordGitHubWebhookDelivery(ctx context.Context, arg sqlc.RecordGitHubWebhookDeliveryParams) (sqlc.RecordGitHubWebhookDeliveryRow, error)
	CompleteGitHubWebhookDelivery(ctx context.Context, arg sqlc.CompleteGitHubWebhookDeliveryParams) error

	// Pull request prompt-attachment lifecycle. ListOwnerTranscriptsForMatching
	// is the matcher's candidate pool; the rest read and write the attachment
	// rows and the transcripts an attachment holds.
	ListOwnerTranscriptsForMatching(ctx context.Context, ownerID pgtype.UUID) ([]sqlc.ListOwnerTranscriptsForMatchingRow, error)
	GetUserByProviderIdentity(ctx context.Context, arg sqlc.GetUserByProviderIdentityParams) (sqlc.User, error)
	CreatePullRequestAttachment(ctx context.Context, arg sqlc.CreatePullRequestAttachmentParams) (sqlc.PullRequestAttachment, error)
	GetPullRequestAttachment(ctx context.Context, id pgtype.UUID) (sqlc.PullRequestAttachment, error)
	LockPullRequestAttachmentArtifacts(ctx context.Context, id pgtype.UUID) (sqlc.PullRequestAttachment, error)
	ListLiveOwnedDigestTranscripts(ctx context.Context, arg sqlc.ListLiveOwnedDigestTranscriptsParams) ([]pgtype.UUID, error)
	GetPullRequestAttachmentForPull(ctx context.Context, arg sqlc.GetPullRequestAttachmentForPullParams) (sqlc.PullRequestAttachment, error)
	UpdatePullRequestAttachmentState(ctx context.Context, arg sqlc.UpdatePullRequestAttachmentStateParams) (sqlc.PullRequestAttachment, error)
	AttachPullRequestTranscript(ctx context.Context, arg sqlc.AttachPullRequestTranscriptParams) error
	ListPullRequestAttachmentTranscripts(ctx context.Context, attachmentID pgtype.UUID) ([]sqlc.PullRequestAttachmentTranscript, error)
	ListAttachmentsBindingTranscript(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.PullRequestAttachment, error)
	ListAttachmentsForCollectiveGrants(ctx context.Context, groupID pgtype.UUID) ([]sqlc.PullRequestAttachment, error)
	ListAttachmentsContainingTranscripts(ctx context.Context, arg sqlc.ListAttachmentsContainingTranscriptsParams) ([]sqlc.PullRequestAttachment, error)
	GetPullRequestAttachmentTranscript(ctx context.Context, arg sqlc.GetPullRequestAttachmentTranscriptParams) (sqlc.PullRequestAttachmentTranscript, error)
	DeletePullRequestAttachmentTranscript(ctx context.Context, arg sqlc.DeletePullRequestAttachmentTranscriptParams) error
	ListPullRequestAttachmentTranscriptSummaries(ctx context.Context, attachmentID pgtype.UUID) ([]sqlc.ListPullRequestAttachmentTranscriptSummariesRow, error)
	DeletePullRequestAttachmentTranscripts(ctx context.Context, attachmentID pgtype.UUID) error
	SetPullRequestAttachmentArtifacts(ctx context.Context, arg sqlc.SetPullRequestAttachmentArtifactsParams) error
	ListAuthorWaitingPromptRequests(ctx context.Context, authorID pgtype.UUID) ([]sqlc.PullRequestAttachment, error)
	ListAuthorAttachmentsForRepo(ctx context.Context, arg sqlc.ListAuthorAttachmentsForRepoParams) ([]sqlc.PullRequestAttachment, error)
	SetPullRequestAttachmentRequester(ctx context.Context, arg sqlc.SetPullRequestAttachmentRequesterParams) (sqlc.PullRequestAttachment, error)
	UpdateUserAttachSettings(ctx context.Context, arg sqlc.UpdateUserAttachSettingsParams) (sqlc.User, error)
	GetCollectiveRepositoryByRepo(ctx context.Context, arg sqlc.GetCollectiveRepositoryByRepoParams) (sqlc.CollectiveRepository, error)

	// Pull request reads for the transcript, home, and collective pages: one
	// candidate read per page or scope, filtered by pullRequestReadable, and the
	// shared remotes behind the repository picker's publisher count.
	ListPullRequestCandidatesByTranscripts(ctx context.Context, arg sqlc.ListPullRequestCandidatesByTranscriptsParams) ([]sqlc.ListPullRequestCandidatesByTranscriptsRow, error)
	ListAttachedPullRequestCandidatesByOwner(ctx context.Context, arg sqlc.ListAttachedPullRequestCandidatesByOwnerParams) ([]sqlc.ListAttachedPullRequestCandidatesByOwnerRow, error)
	ListAttachedPullRequestCandidatesByGroup(ctx context.Context, arg sqlc.ListAttachedPullRequestCandidatesByGroupParams) ([]sqlc.ListAttachedPullRequestCandidatesByGroupRow, error)
	ListCollectiveSharedRemotes(ctx context.Context, groupID pgtype.UUID) ([]sqlc.ListCollectiveSharedRemotesRow, error)
}

// Compile-time assertion: *sqlc.Queries must satisfy Querier.
var _ Querier = (*sqlc.Queries)(nil)
