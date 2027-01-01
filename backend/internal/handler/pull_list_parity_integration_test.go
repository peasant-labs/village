//go:build integration

package handler

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/pull_list_parity.yaml
var pullListParityYAML []byte

//go:embed testdata/pull_list_reference.sql
var pullListReferenceSQL string

// pullListParityTarget is how a fixture annotation targets its transcript.
type pullListParityTarget string

const (
	pullTargetExact           pullListParityTarget = "exact"
	pullTargetSession         pullListParityTarget = "owner_session"
	pullTargetEntry           pullListParityTarget = "owner_entry"
	pullTargetAssociation     pullListParityTarget = "owner_association"
	pullTargetExactAndSession pullListParityTarget = "exact_and_session"
	pullTargetOtherLocalID    pullListParityTarget = "other_local_id"
)

type pullListParityShare struct {
	Collective   string `yaml:"collective"`
	Status       string `yaml:"status"`
	BeforeAccess bool   `yaml:"before_access"`
}

type pullListParityTranscript struct {
	Name        string                 `yaml:"name"`
	Owner       string                 `yaml:"owner"`
	Visibility  string                 `yaml:"visibility"`
	Minute      *int                   `yaml:"minute"`
	LocalID     string                 `yaml:"local_id"`
	Unavailable bool                   `yaml:"unavailable"`
	Shares      []pullListParityShare  `yaml:"shares"`
	Annotations []pullListParityTarget `yaml:"annotations"`
	Count       int64                  `yaml:"count"`
}

type pullListParityFixture struct {
	RequiredReaders     []string `yaml:"required_readers"`
	RequiredTranscripts []string `yaml:"required_transcripts"`
	Collectives         map[string]struct {
		Access string `yaml:"access"`
	} `yaml:"collectives"`
	People      map[string]map[string]string `yaml:"people"`
	Transcripts []pullListParityTranscript   `yaml:"transcripts"`
	Readers     map[string]struct {
		All         []string `yaml:"all"`
		Collectives []string `yaml:"collectives"`
	} `yaml:"readers"`
}

func loadPullListParityFixture(t *testing.T) pullListParityFixture {
	t.Helper()
	f, err := decodeFixtureDocument[pullListParityFixture](pullListParityYAML)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tr := range f.Transcripts {
		names = append(names, tr.Name)
	}
	if len(names) == 0 || !slices.Equal(names, f.RequiredTranscripts) {
		t.Fatalf("the fixture holds the transcripts %v, want %v", names, f.RequiredTranscripts)
	}
	if readers := slices.Sorted(maps.Keys(f.Readers)); len(readers) == 0 || !slices.Equal(readers, slices.Sorted(slices.Values(f.RequiredReaders))) {
		t.Fatalf("the fixture holds the readers %v, want %v", readers, f.RequiredReaders)
	}
	return f
}

func pullListReferenceStatement(t *testing.T, name string) string {
	t.Helper()
	_, body, found := strings.Cut(pullListReferenceSQL, "-- name: "+name+"\n")
	if !found {
		t.Fatalf("pull_list_reference.sql has no statement %s", name)
	}
	body, _, _ = strings.Cut(body, "-- name: ")
	return body
}

type pullListParityWorld struct {
	people, collectives map[string]pgtype.UUID
	names               map[pgtype.UUID]string
	ids                 []pgtype.UUID
}

func seedPullListParityWorld(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f pullListParityFixture) pullListParityWorld {
	t.Helper()
	w := pullListParityWorld{people: map[string]pgtype.UUID{}, collectives: map[string]pgtype.UUID{}, names: map[pgtype.UUID]string{}}
	run := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for i, person := range slices.Sorted(maps.Keys(f.People)) {
		id := pullInsertUser(t, ctx, pool, 982001+int64(i), "pull-parity-"+run+"-"+person)
		w.people[person] = id
		t.Cleanup(func() { cleanupOwners(t, ctx, pool, id) })
	}
	for _, name := range slices.Sorted(maps.Keys(f.Collectives)) {
		id := pullInsertGroup(t, ctx, pool, w.people["collective_owner"], "pull-parity-"+run+"-"+name)
		w.collectives[name] = id
		t.Cleanup(func() { exec(`DELETE FROM groups WHERE id = $1`, id) })
		exec(`UPDATE groups SET acceptance_mode = 'curated', data_access = 'members_only', linked_github_org = $2 WHERE id = $1`, id, "org-"+run+"-"+name)
	}
	for person, roles := range f.People {
		for collective, role := range roles {
			pullAddMember(t, ctx, pool, w.collectives[collective], w.people[person], role)
		}
	}

	// Ids share a random prefix and count up, so they sort in fixture order. The
	// rows are written last to first, so no read gets that order for nothing.
	prefix := uuid.New()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	w.ids = make([]pgtype.UUID, len(f.Transcripts))
	for i, tr := range slices.Backward(f.Transcripts) {
		id := prefix
		binary.BigEndian.PutUint32(id[12:], uint32(i+1))
		localID := tr.LocalID
		if localID == "" {
			localID = tr.Name
		}
		var published *time.Time
		if tr.Minute != nil {
			at := base.Add(time.Duration(*tr.Minute) * time.Minute)
			published = &at
		}
		execAsSystem(t, ctx, pool, `INSERT INTO transcripts (id, owner_id, local_id, title, visibility, model_provider, model_name, blob_key, blob_size_bytes, schema_version, content_hash, wrapped_data_key, encryption_algorithm, key_version, project_hash, published_at)
			VALUES ($1, $2, $3, $4, $5, 'claude-code', 'm', $6, 1, '0.1.0', $7, 'fixture-wrapped-data-key', 'aes-256-gcm-random-nonce-v1', 1, $8, $9)`,
			toPgUUID(id), w.people[tr.Owner], localID, "title "+tr.Name, tr.Visibility, "blob/"+id.String(), "hash-"+tr.Name, fixtureProjectHash(localID), published)
		w.ids[i] = toPgUUID(id)
		w.names[toPgUUID(id)] = tr.Name
	}

	for _, before := range []bool{true, false} {
		if !before {
			for name, collective := range f.Collectives {
				exec(`UPDATE groups SET data_access = $2 WHERE id = $1`, w.collectives[name], collective.Access)
			}
		}
		for i, tr := range f.Transcripts {
			for _, share := range tr.Shares {
				if share.BeforeAccess == before {
					pullShare(t, ctx, pool, w.ids[i], w.collectives[share.Collective], share.Status)
				}
			}
		}
	}

	for i, tr := range f.Transcripts {
		localID := tr.LocalID
		if localID == "" {
			localID = tr.Name
		}
		owner, reader := w.people[tr.Owner], w.people["collective_owner"]
		for n, kind := range tr.Annotations {
			hash := fmt.Sprintf("%s-%s-%d", run, tr.Name, n)
			insert := `INSERT INTO annotations (content_hash, type_id, value, annotator_kind, owner_id, target_kind, session_id, entry_session_id, entry_index, target_association_id, target_transcript_id)
				VALUES ($1, 'quality', 'x', 'human', `
			switch kind {
			case pullTargetExact:
				exec(insert+`$2, 'session', $3, NULL, NULL, NULL, $4)`, hash, reader, "viewer-"+hash, w.ids[i])
			case pullTargetSession:
				exec(insert+`$2, 'session', $3, NULL, NULL, NULL, NULL)`, hash, owner, localID)
			case pullTargetEntry:
				exec(insert+`$2, 'entry', NULL, $3, 1, NULL, NULL)`, hash, owner, localID)
			case pullTargetExactAndSession:
				exec(insert+`$2, 'session', $3, NULL, NULL, NULL, $4)`, hash, owner, localID, w.ids[i])
			case pullTargetOtherLocalID:
				exec(insert+`$2, 'session', $3, NULL, NULL, NULL, NULL)`, hash, reader, localID)
			case pullTargetAssociation:
				exec(`INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha) VALUES ($1, $2, $3, $4)`, owner, "assoc-"+hash, w.ids[i], "commit-"+hash)
				exec(insert+`$2, 'association', NULL, NULL, NULL, $3, NULL)`, hash, owner, "assoc-"+hash)
			default:
				t.Fatalf("%s has an unknown annotation target %q", tr.Name, kind)
			}
		}
		if tr.Unavailable {
			exec(`UPDATE transcripts SET content_state = 'unavailable' WHERE id = $1`, w.ids[i])
		}
	}
	return w
}

// TestPullListsMatchTheReferenceStatements reads one library as each kind of
// reader, through the served statements and through the plain reference ones, and
// requires the same rows, order, annotation counts and totals from both, on
// every page of several sizes. Both must also equal the lists in the fixture.
func TestPullListsMatchTheReferenceStatements(t *testing.T) {
	ctx := context.Background()
	pool := govTestPool(t)
	t.Cleanup(pool.Close)
	f := loadPullListParityFixture(t)
	w := seedPullListParityWorld(t, ctx, pool, f)
	queries := sqlc.New(pool)

	counts := map[string]int64{}
	for _, tr := range f.Transcripts {
		counts[tr.Name] = tr.Count
	}
	collectives := slices.Collect(maps.Values(w.collectives))

	for _, reader := range f.RequiredReaders {
		user := w.people[reader]
		wanted := f.Readers[reader]
		scopes := []struct {
			name      string
			want      []string
			listName  string
			countName string
			list      func(limit, offset int32) ([]sqlc.ListPullableTranscriptsRow, error)
			count     func() (int64, error)
		}{
			{
				name: "all", want: wanted.All, listName: "ListPullableTranscripts", countName: "CountPullableTranscripts",
				list: func(limit, offset int32) ([]sqlc.ListPullableTranscriptsRow, error) {
					return queries.ListPullableTranscripts(ctx, sqlc.ListPullableTranscriptsParams{UserID: user, Limit: limit, Offset: offset})
				},
				count: func() (int64, error) { return queries.CountPullableTranscripts(ctx, user) },
			},
			{
				name: "collectives", want: wanted.Collectives, listName: "ListPullableTranscriptsInCollective", countName: "CountPullableTranscriptsInCollective",
				list: func(limit, offset int32) ([]sqlc.ListPullableTranscriptsRow, error) {
					rows, err := queries.ListPullableTranscriptsInCollective(ctx, sqlc.ListPullableTranscriptsInCollectiveParams{UserID: user, Collectives: collectives, PageLimit: limit, PageOffset: offset})
					out := make([]sqlc.ListPullableTranscriptsRow, 0, len(rows))
					for _, row := range rows {
						out = append(out, sqlc.ListPullableTranscriptsRow(row))
					}
					return out, err
				},
				count: func() (int64, error) {
					return queries.CountPullableTranscriptsInCollective(ctx, sqlc.CountPullableTranscriptsInCollectiveParams{UserID: user, Collectives: collectives})
				},
			},
		}
		for _, scope := range scopes {
			t.Run(reader+"/"+scope.name, func(t *testing.T) {
				args := pgx.NamedArgs{"user_id": user, "collectives": collectives}
				var referenceTotal int64
				if err := pool.QueryRow(ctx, pullListReferenceStatement(t, scope.countName), args).Scan(&referenceTotal); err != nil {
					t.Fatal(err)
				}
				total, err := scope.count()
				if err != nil {
					t.Fatal(err)
				}
				if total != referenceTotal || total != int64(len(scope.want)) {
					t.Fatalf("total = %d, reference %d, want %d", total, referenceTotal, len(scope.want))
				}
				for _, size := range []int32{1, 3, 4, 100} {
					got := []string{}
					for offset := int32(0); offset <= int32(len(scope.want)); offset += size {
						args["page_limit"], args["page_offset"] = size, offset
						rows, err := pool.Query(ctx, pullListReferenceStatement(t, scope.listName), args)
						if err != nil {
							t.Fatal(err)
						}
						reference, err := pgx.CollectRows(rows, pgx.RowToStructByName[sqlc.ListPullableTranscriptsRow])
						if err != nil {
							t.Fatal(err)
						}
						served, err := scope.list(size, offset)
						if err != nil {
							t.Fatal(err)
						}
						if len(served) != len(reference) || len(served) > 0 && !reflect.DeepEqual(served, reference) {
							t.Fatalf("page size %d offset %d:\nserved    %+v\nreference %+v", size, offset, served, reference)
						}
						for _, row := range served {
							name := w.names[row.ID]
							got = append(got, name)
							if row.AnnotationCount != counts[name] {
								t.Errorf("%s counts %d annotations, want %d", name, row.AnnotationCount, counts[name])
							}
						}
					}
					if !slices.Equal(got, scope.want) {
						t.Fatalf("pages of %d list %v, want %v", size, got, scope.want)
					}
				}
			})
		}

		t.Run(reader+"/by_ids", func(t *testing.T) {
			rows, err := pool.Query(ctx, pullListReferenceStatement(t, "ListPullableTranscriptsByIDs"), pgx.NamedArgs{"user_id": user, "transcript_ids": w.ids})
			if err != nil {
				t.Fatal(err)
			}
			reference, err := pgx.CollectRows(rows, pgx.RowToStructByName[sqlc.ListPullableTranscriptsByIDsRow])
			if err != nil {
				t.Fatal(err)
			}
			slices.SortFunc(reference, func(a, b sqlc.ListPullableTranscriptsByIDsRow) int {
				return slices.Compare(a.ID.Bytes[:], b.ID.Bytes[:])
			})
			// Reading through the id index would return the rows in order by
			// itself, so this read may not use it.
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, `SET LOCAL enable_indexscan = off`); err != nil {
				t.Fatal(err)
			}
			asked := slices.Concat(w.ids, w.ids[:1], []pgtype.UUID{toPgUUID(uuid.New())})
			slices.Reverse(asked)
			served, err := sqlc.New(tx).ListPullableTranscriptsByIDs(ctx, sqlc.ListPullableTranscriptsByIDsParams{UserID: user, TranscriptIds: asked})
			if err != nil {
				t.Fatal(err)
			}
			if len(served) != len(reference) || len(served) > 0 && !reflect.DeepEqual(served, reference) {
				t.Fatalf("served    %+v\nreference %+v", served, reference)
			}
			// This read also answers for a transcript whose content is lost.
			readable := map[string]bool{}
			for _, row := range served {
				readable[w.names[row.ID]] = true
			}
			for _, name := range wanted.All {
				if !readable[name] {
					t.Errorf("the by-ids read leaves out %s", name)
				}
				delete(readable, name)
			}
			delete(readable, "content_lost")
			if len(readable) != 0 {
				t.Errorf("the by-ids read adds %v", readable)
			}
		})
	}
}
