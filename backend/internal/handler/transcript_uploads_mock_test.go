package handler

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// The upload statements run against PostgreSQL in the integration tests. A unit
// test that reaches one fails loudly.

func (m *mockQuerier) LockUploadOwner(ctx context.Context, ownerID pgtype.UUID) (pgtype.UUID, error) {
	panic("LockUploadOwner: not stubbed")
}

func (m *mockQuerier) SumOpenTranscriptUploads(ctx context.Context, arg sqlc.SumOpenTranscriptUploadsParams) (sqlc.SumOpenTranscriptUploadsRow, error) {
	panic("SumOpenTranscriptUploads: not stubbed")
}

func (m *mockQuerier) LockPublishOwner(context.Context, pgtype.UUID) error { return nil }

func (m *mockQuerier) LockOwnerPublishes(context.Context, pgtype.UUID) error { return nil }

func (m *mockQuerier) CreateTranscriptUpload(ctx context.Context, arg sqlc.CreateTranscriptUploadParams) (pgtype.UUID, error) {
	panic("CreateTranscriptUpload: not stubbed")
}

func (m *mockQuerier) GetOpenTranscriptUpload(ctx context.Context, arg sqlc.GetOpenTranscriptUploadParams) (sqlc.TranscriptUpload, error) {
	panic("GetOpenTranscriptUpload: not stubbed")
}

func (m *mockQuerier) LockOpenTranscriptUpload(ctx context.Context, arg sqlc.LockOpenTranscriptUploadParams) (pgtype.UUID, error) {
	panic("LockOpenTranscriptUpload: not stubbed")
}

func (m *mockQuerier) EndTranscriptUpload(ctx context.Context, arg sqlc.EndTranscriptUploadParams) (int64, error) {
	panic("EndTranscriptUpload: not stubbed")
}

func (m *mockQuerier) CreateTranscriptUploadPart(ctx context.Context, arg sqlc.CreateTranscriptUploadPartParams) (int64, error) {
	panic("CreateTranscriptUploadPart: not stubbed")
}

func (m *mockQuerier) ReplaceStoredTranscriptUploadPart(ctx context.Context, arg sqlc.ReplaceStoredTranscriptUploadPartParams) ([]sqlc.TranscriptUploadPart, error) {
	panic("ReplaceStoredTranscriptUploadPart: not stubbed")
}

func (m *mockQuerier) MarkTranscriptUploadPartStored(ctx context.Context, objectKey string) (int64, error) {
	panic("MarkTranscriptUploadPartStored: not stubbed")
}

func (m *mockQuerier) ListStoredTranscriptUploadParts(ctx context.Context, uploadID pgtype.UUID) ([]sqlc.TranscriptUploadPart, error) {
	panic("ListStoredTranscriptUploadParts: not stubbed")
}

func (m *mockQuerier) DeleteTranscriptUploadPart(ctx context.Context, objectKey string) error {
	panic("DeleteTranscriptUploadPart: not stubbed")
}

func (m *mockQuerier) ListEndedTranscriptUploads(ctx context.Context, arg sqlc.ListEndedTranscriptUploadsParams) ([]pgtype.UUID, error) {
	panic("ListEndedTranscriptUploads: not stubbed")
}

func (m *mockQuerier) ListRemovableTranscriptUploadParts(ctx context.Context, arg sqlc.ListRemovableTranscriptUploadPartsParams) ([]sqlc.TranscriptUploadPart, error) {
	panic("ListRemovableTranscriptUploadParts: not stubbed")
}

func (m *mockQuerier) DeleteEmptyTranscriptUpload(ctx context.Context, id pgtype.UUID) error {
	panic("DeleteEmptyTranscriptUpload: not stubbed")
}

func (m *mockQuerier) ListUnstoredTranscriptUploadParts(ctx context.Context, arg sqlc.ListUnstoredTranscriptUploadPartsParams) ([]sqlc.TranscriptUploadPart, error) {
	panic("ListUnstoredTranscriptUploadParts: not stubbed")
}
