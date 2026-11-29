//go:build integration

package router

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	mathrand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/redact"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/handler"
	"github.com/peasant-labs/village/backend/internal/storage"
)

type memObjectStore struct {
	mu      sync.Mutex
	objects map[storage.ObjectKey][]byte
}

func (m *memObjectStore) Put(_ context.Context, key storage.ObjectKey, data []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.objects == nil {
		m.objects = map[storage.ObjectKey][]byte{}
	}
	m.objects[key] = append([]byte(nil), data...)
	return nil
}

func (m *memObjectStore) Get(_ context.Context, key storage.ObjectKey) ([]byte, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.objects[key]
	if !ok {
		return nil, "", fmt.Errorf("missing object %s", key)
	}
	return append([]byte(nil), data...), "application/octet-stream", nil
}

func (m *memObjectStore) GetBounded(ctx context.Context, key storage.ObjectKey, maxBytes int64) ([]byte, string, error) {
	data, ct, err := m.Get(ctx, key)
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("object %s exceeds %d bytes", key, maxBytes)
	}
	return data, ct, nil
}

func (m *memObjectStore) Delete(_ context.Context, key storage.ObjectKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

// TestContractEnforcedOperations_RefuseUnknownFieldThroughProductionRouter
// sends an unknown-field JSON body for every operation in
// handler.ContractEnforcedOperations() through the production router
// (router.New) and asserts 400 naming the undeclared field.
func TestContractEnforcedOperations_RefuseUnknownFieldThroughProductionRouter(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to run the production-router unknown-field test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := database.RunMigrations(pool); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	githubID := int64(8_000_000_000) + mathrand.Int64N(1_000_000_000)
	login := "contract-body-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	var owner uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1, $2, $1::bigint::text) RETURNING id
	`, githubID, login).Scan(&owner); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	var groupID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO groups (name, description, acceptance_mode, data_access, created_by)
		VALUES ($1, 'contract body probe', 'open', 'members_only', $2)
		RETURNING id
	`, "contract-body-group-"+login, owner).Scan(&groupID); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO group_members (group_id, user_id, role, origin)
		VALUES ($1, $2, 'owner', 'creator')
	`, groupID, owner); err != nil {
		t.Fatalf("insert group member: %v", err)
	}

	transcript := uuid.New()
	asSystem := func(sql string, args ...any) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SELECT set_config('app.actor_id', $1, true), set_config('app.transcript_writer_version', '1', true)", database.SystemActorID); err != nil {
			t.Fatalf("declare system actor: %v", err)
		}
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit: %v", err)
		}
	}
	t.Cleanup(func() {
		asSystem(`DELETE FROM transcripts WHERE id = $1`, transcript)
		if _, err := pool.Exec(ctx, `DELETE FROM groups WHERE id = $1`, groupID); err != nil {
			t.Errorf("delete group: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, owner); err != nil {
			t.Errorf("delete user: %v", err)
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Errorf("begin audit purge: %v", err)
			return
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET LOCAL app.audit_maintenance = 'on'"); err != nil {
			t.Errorf("set maintenance escape: %v", err)
			return
		}
		if _, err := tx.Exec(ctx, `DELETE FROM transcript_governance_events_audit WHERE transcript_id = $1`, transcript); err != nil {
			t.Errorf("purge audit rows: %v", err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			t.Errorf("commit audit purge: %v", err)
		}
	})

	stored, err := os.ReadFile(journeyContentFixture)
	if err != nil {
		t.Fatalf("read transcript fixture: %v", err)
	}
	ring, err := config.ParseTranscriptKeyring("1", `{"1":"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="}`)
	if err != nil {
		t.Fatalf("construct keyring: %v", err)
	}
	blobs, err := storage.NewEncryptedTranscriptStore(&memObjectStore{}, ring)
	if err != nil {
		t.Fatalf("construct encrypted store: %v", err)
	}
	descriptor, identity, err := blobs.Write(ctx, transcript, stored)
	if err != nil {
		t.Fatalf("write encrypted transcript: %v", err)
	}
	asSystem(`
		INSERT INTO transcripts (id, owner_id, local_id, title, visibility, model_provider, model_name, blob_key, blob_size_bytes,
		                         schema_version, content_hash, wrapped_data_key, encryption_algorithm, key_version, project_hash)
		VALUES ($1, $2, $3, 'contract body probe', 'private', 'claude-code', 'model', $4, $5, '0.1.0', $6, $7, $8, $9, $10)
	`, transcript, owner, "contract-body-"+transcript.String(), string(descriptor.ObjectKey()), identity.PlaintextSize(), string(identity.Hash()),
		descriptor.WrappedDEK(), string(descriptor.Algorithm()), descriptor.KeyVersion(), strings.Repeat("8", 64))

	titles, err := redact.NewTitlePipeline()
	if err != nil {
		t.Fatalf("construct title pipeline: %v", err)
	}
	key, err := rsa.GenerateKey(cryptorand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	cfg := &config.Config{
		JWTSecret:           "contract-body-prod-router-secret",
		FrontendURL:         "https://app.example.com",
		GitHubAppID:         "1",
		GitHubAppSlug:       "village-test",
		GitHubAppPrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	}
	routes := New(cfg, pool, blobs, titles)
	token, err := auth.CreateToken(cfg.JWTSecret, owner, login)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	const extraField = "undeclared_extra_field"
	for _, op := range handler.ContractEnforcedOperations() {
		t.Run(op.String(), func(t *testing.T) {
			idValue := transcript.String()
			if strings.Contains(op.Path, "/groups/") || strings.Contains(op.Path, "/collectives/") {
				idValue = groupID.String()
			}
			target := strings.NewReplacer(
				"{id}", idValue,
				"{userID}", owner.String(),
				"{transcriptID}", transcript.String(),
				"{orgLogin}", "acme",
				"{projectHash}", strings.Repeat("a", 64),
			).Replace(op.Path)
			req := httptest.NewRequest(op.Method, target, strings.NewReader(`{"`+extraField+`":"unexpected"}`))
			req.Header.Set("Content-Type", "application/json")
			if op.Path != schemaRoute.VillageCliExchangeCode.Pattern() {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if !strings.Contains(body, "request body failed contract validation: ") {
				t.Fatalf("body lacks contract prefix: %s", body)
			}
			if !strings.Contains(body, extraField) {
				t.Fatalf("body %q does not name undeclared field %q", body, extraField)
			}
		})
	}
}
