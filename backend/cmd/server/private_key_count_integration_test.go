//go:build integration

package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/storage"
)

//go:embed testdata/private_key_count.yaml
var privateKeyCountYAML []byte

type privateKeyCountTranscript struct {
	Name       string `yaml:"name"`
	Owner      int    `yaml:"owner"`
	Visibility string `yaml:"visibility"`
	SubagentOf string `yaml:"subagent_of"`
	Content    string `yaml:"content"`
	RowSize    int64  `yaml:"row_size"`
	Reads      int    `yaml:"reads"`
}

type privateKeyCountFixture struct {
	Required       []string                    `yaml:"required"`
	Transcripts    []privateKeyCountTranscript `yaml:"transcripts"`
	Complete       []string                    `yaml:"complete"`
	RequiredUnread []string                    `yaml:"required_unread"`
	Unread         []privateKeyCountTranscript `yaml:"unread"`
	Incomplete     []string                    `yaml:"incomplete"`
}

func loadPrivateKeyCountFixture(t *testing.T) privateKeyCountFixture {
	t.Helper()
	var f privateKeyCountFixture
	decoder := yaml.NewDecoder(bytes.NewReader(privateKeyCountYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil {
		t.Fatal(err)
	}
	names := func(transcripts []privateKeyCountTranscript) (out []string) {
		for _, transcript := range transcripts {
			out = append(out, transcript.Name)
		}
		return out
	}
	if !slices.Equal(names(f.Transcripts), f.Required) || !slices.Equal(names(f.Unread), f.RequiredUnread) {
		t.Fatalf("fixture holds %v and %v, want %v and %v", names(f.Transcripts), names(f.Unread), f.Required, f.RequiredUnread)
	}
	return f
}

// objectServer is object storage as the server's S3 client sees it. It holds
// what the test put there and records every request that is not a read.
type objectServer struct {
	mu      sync.Mutex
	objects map[storage.ObjectKey][]byte
	failing map[storage.ObjectKey]bool
	writes  []string
	reads   int
	onRead  func(reads int)
}

func (s *objectServer) Put(_ context.Context, key storage.ObjectKey, body []byte, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = bytes.Clone(body)
	return nil
}
func (s *objectServer) Get(context.Context, storage.ObjectKey) ([]byte, string, error) {
	panic("the count reads over HTTP")
}
func (s *objectServer) GetBounded(context.Context, storage.ObjectKey, int64) ([]byte, string, error) {
	panic("the count reads over HTTP")
}
func (s *objectServer) Delete(context.Context, storage.ObjectKey) error {
	panic("the count deletes nothing")
}

func (s *objectServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	_, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	key := storage.ObjectKey(path)
	if r.Method != http.MethodGet {
		s.writes = append(s.writes, r.Method)
	}
	s.reads++
	body, found := s.objects[key]
	failing, onRead, reads := s.failing[key], s.onRead, s.reads
	s.mu.Unlock()
	if onRead != nil {
		onRead(reads)
		s.set(func() {}) // what onRead changed is visible to the next to lock
	}
	switch {
	case failing:
		w.WriteHeader(http.StatusForbidden)
	case !found:
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<Error><Code>NoSuchKey</Code><Message>none</Message></Error>"))
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}
}

// set changes or reads the server's state between two requests.
func (s *objectServer) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

type privateKeyCountWorld struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	url     *url.URL
	objects *objectServer
	store   *storage.EncryptedTranscriptStore
	secrets []string // nothing here may appear in a line or an error
	keyLine string
	ids     map[string]uuid.UUID
	owners  map[int]uuid.UUID
}

func newPrivateKeyCountWorld(t *testing.T) *privateKeyCountWorld {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL is required; refusing to skip the private key count proof")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := "village_keycount_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	target.Path = "/" + name
	pool, err := pgxpool.New(ctx, target.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const keyring = `{"1":"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="}`
	keys, err := config.ParseTranscriptKeyring("1", keyring)
	if err != nil {
		t.Fatal(err)
	}
	objects := &objectServer{objects: map[storage.ObjectKey][]byte{}, failing: map[storage.ObjectKey]bool{}}
	store, err := storage.NewEncryptedTranscriptStore(objects, keys)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(objects)
	t.Cleanup(server.Close)
	for key, value := range map[string]string{
		"S3_ENDPOINT": server.URL, "S3_BUCKET": "made-up-bucket", "S3_ACCESS_KEY": "made-up-access", "S3_SECRET_KEY": "made-up-secret",
		"S3_USE_PATH_STYLE": "true", "S3_REGION": "us-east-1",
		"TRANSCRIPT_KEK_ACTIVE_VERSION": "1", "TRANSCRIPT_KEK_KEYRING": keyring,
	} {
		t.Setenv(key, value)
	}
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	line := make([]byte, 64)
	for i := range line {
		line[i] = letters[rand.IntN(len(letters))]
	}
	return &privateKeyCountWorld{
		t: t, ctx: ctx, pool: pool, url: target, objects: objects, store: store, keyLine: string(line),
		secrets: []string{string(line), "made-up-", "PRIVATE"}, ids: map[string]uuid.UUID{}, owners: map[int]uuid.UUID{},
	}
}

func (w *privateKeyCountWorld) exec(sql string, args ...any) {
	w.t.Helper()
	err := pgx.BeginFunc(w.ctx, w.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, "SELECT set_config('app.actor_id',$1,true),set_config('app.transcript_writer_version','1',true)", database.SystemActorID); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, sql, args...)
		return err
	})
	if err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// add stores one transcript the way a publish does: encrypted, under a key of
// its own, with a row that describes it.
func (w *privateKeyCountWorld) add(transcript privateKeyCountTranscript) storage.ObjectKey {
	w.t.Helper()
	owner, known := w.owners[transcript.Owner]
	if !known {
		owner = uuid.New()
		w.owners[transcript.Owner] = owner
		login := "made-up-owner-" + strconv.Itoa(transcript.Owner)
		w.exec(`INSERT INTO users (id, github_id, github_username, provider_user_id) VALUES ($1, $2, $3, $4)`, owner, 7000+transcript.Owner, login, strconv.Itoa(7000+transcript.Owner))
		w.secrets = append(w.secrets, owner.String())
	}
	content, err := json.Marshal(map[string]string{"text": strings.ReplaceAll(transcript.Content, "{key}", w.keyLine)})
	if err != nil {
		w.t.Fatal(err)
	}
	id := uuid.New()
	descriptor, identity, err := w.store.Write(w.ctx, id, content)
	if err != nil {
		w.t.Fatal(err)
	}
	w.ids[transcript.Name] = id
	w.secrets = append(w.secrets, id.String(), string(descriptor.ObjectKey()), string(identity.Hash()))
	size := identity.PlaintextSize()
	if transcript.RowSize > 0 {
		size = transcript.RowSize
	}
	var parent *string
	if transcript.SubagentOf != "" {
		session := "made-up-session-" + transcript.SubagentOf
		parent = &session
	}
	w.exec(`INSERT INTO transcripts (id, owner_id, local_id, parent_session_id, title, visibility, model_provider, blob_key, blob_size_bytes, schema_version, content_hash, wrapped_data_key, encryption_algorithm, key_version, project_hash)
		VALUES ($1, $2, $3, $4, 'made-up-title', $5, 'claude', $6, $7, '2', $8, $9, $10, $11, 'b7c2a90e4d18')`,
		id, owner, "made-up-session-"+transcript.Name, parent, transcript.Visibility, string(descriptor.ObjectKey()), size, string(identity.Hash()),
		descriptor.WrappedDEK(), string(descriptor.Algorithm()), int32(descriptor.KeyVersion()))
	return descriptor.ObjectKey()
}

// snapshot is every row of every table, and every object.
func (w *privateKeyCountWorld) snapshot() string {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1`)
	if err != nil {
		w.t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		w.t.Fatal(err)
	}
	var out strings.Builder
	for _, table := range tables {
		var sum string
		if err := w.pool.QueryRow(w.ctx, `SELECT count(*) || ' ' || md5(COALESCE(string_agg(r::text, '|' ORDER BY r::text), '')) FROM `+pgx.Identifier{table}.Sanitize()+` r`).Scan(&sum); err != nil {
			w.t.Fatal(err)
		}
		out.WriteString(table + " " + sum + "\n")
	}
	return out.String()
}

// count runs the command the way an operator does and returns what it printed.
func (w *privateKeyCountWorld) count(databaseURL string) (string, error) {
	w.t.Helper()
	w.t.Setenv("DATABASE_URL", databaseURL)
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	err := run(w.ctx, []string{"-count-private-keys"})
	w.objects.set(func() {})
	out := logs.String()
	if err != nil {
		out += "error: " + err.Error()
	}
	for _, secret := range w.secrets {
		if strings.Contains(out, secret) {
			w.t.Errorf("the output holds %q:\n%s", secret, out)
		}
	}
	return out, err
}

func (w *privateKeyCountWorld) requireOutcome(what, out string, err error, complete bool, parts ...string) {
	w.t.Helper()
	if complete != (err == nil) || complete != strings.Contains(out, "private_key_count_complete") || complete == strings.Contains(out, "private_key_count_incomplete") {
		w.t.Errorf("%s: complete should be %v, error %v:\n%s", what, complete, err, out)
	}
	for _, part := range parts {
		if !strings.Contains(out+" ", " "+part+" ") && !strings.Contains(out, " "+part+"\n") {
			w.t.Errorf("%s does not say %q:\n%s", what, part, out)
		}
	}
}

// TestRunPrivateKeyCount goes through run(), DATABASE_URL and the server's own
// S3 client and decryption.
func TestRunPrivateKeyCount(t *testing.T) {
	f := loadPrivateKeyCountFixture(t)
	w := newPrivateKeyCountWorld(t)

	// No table yet: no number at all, and no migration.
	out, err := w.count(w.url.String())
	w.requireOutcome("a database without the tables", out, err, false)
	if strings.Contains(out, "with_key_text") || strings.Contains(out, "checked=") {
		t.Errorf("a run without a list reports counts:\n%s", out)
	}
	if tables := w.snapshot(); tables != "" {
		t.Fatalf("the command created tables, want no migration: %s", tables)
	}
	if err := database.RunMigrations(w.pool); err != nil {
		t.Fatal(err)
	}
	out, err = w.count(w.url.String())
	w.requireOutcome("no transcripts", out, err, true, "transcripts=0", "checked=0")

	for _, transcript := range f.Transcripts {
		w.add(transcript)
	}
	conn, err := w.pool.Acquire(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	connected := []string{"host=" + host, "port=" + port, "database=" + strings.TrimPrefix(w.url.Path, "/")}
	before := w.snapshot()
	out, err = w.count(w.url.String())
	w.requireOutcome("every transcript readable", out, err, true, append(f.Complete, connected...)...)
	if after := w.snapshot(); after != before {
		t.Errorf("the count changed the database:\n%s\nwas\n%s", after, before)
	}
	// The value of every attribute is a number, except in the log line itself, the
	// names of the database and the fixed note.
	const note = `note="may include example keys"`
	if !strings.Contains(out, note) {
		t.Errorf("the counts do not say %s:\n%s", note, out)
	}
	for _, attr := range regexp.MustCompile(`(\w+)=(\S+)`).FindAllStringSubmatch(strings.ReplaceAll(out, note, ""), -1) {
		if _, err := strconv.Atoi(attr[2]); err != nil && !slices.Contains([]string{"time", "level", "msg", "host", "database"}, attr[1]) {
			t.Errorf("%s is no number", attr[0])
		}
	}

	for _, transcript := range f.Unread {
		key := w.add(transcript)
		id := w.ids[transcript.Name]
		switch transcript.Name {
		case "content_unavailable":
			w.exec(`UPDATE transcripts SET content_state = 'unavailable' WHERE id = $1`, id)
		case "object_missing":
			w.objects.set(func() { delete(w.objects.objects, key) })
		case "storage_failed":
			w.objects.set(func() { w.objects.failing[key] = true })
		case "damaged":
			w.objects.set(func() { w.objects.objects[key][20] ^= 1 })
		case "no_data_key":
			w.exec(`UPDATE transcripts SET key_version = 9 WHERE id = $1`, id)
		}
		w.objects.set(func() { w.objects.reads = 0 })
		out, err := w.count(w.url.String())
		if got := w.objects.reads - len(f.Transcripts); got != transcript.Reads {
			t.Errorf("%s: its object was read %d times, want %d", transcript.Name, got, transcript.Reads)
		}
		w.requireOutcome(transcript.Name, out, err, false, append(f.Incomplete, "not_checked_"+transcript.Name+"=1")...)
		w.exec(`DELETE FROM transcripts WHERE id = $1`, id)
	}
	// The last run reads the table through a view that fails unless PostgreSQL
	// refuses writes in the transaction.
	w.exec(`CREATE FUNCTION require_read_only() RETURNS boolean LANGUAGE plpgsql AS $$ BEGIN
		IF current_setting('transaction_read_only') <> 'on' THEN RAISE EXCEPTION 'writable'; END IF; RETURN true; END $$`)
	w.exec(`ALTER TABLE transcripts RENAME TO stored_transcripts`)
	w.exec(`CREATE VIEW transcripts AS SELECT * FROM stored_transcripts WHERE require_read_only()`)
	out, err = w.count(w.url.String())
	w.requireOutcome("transactions that refuse writes", out, err, true, f.Complete...)
	if len(w.objects.writes) != 0 {
		t.Errorf("object storage saw %v, want reads only", w.objects.writes)
	}

	for what, bad := range map[string]func(*url.URL){
		"a missing database": func(u *url.URL) { u.Path = "/made-up-database" },
		"a host that refuses": func(u *url.URL) {
			u.User, u.Host = url.UserPassword("made-up-user", "made-up-password"), "127.0.0.1:1"
		},
		"a bad sslmode": func(u *url.URL) { u.RawQuery = "sslmode=made-up-mode" },
	} {
		target := *w.url
		bad(&target)
		out, err := w.count(target.String())
		if err == nil || strings.Contains(out, "private_key_count_complete") || strings.Contains(out, "with_key_text") {
			t.Errorf("%s = %v:\n%s", what, err, out)
		}
	}
}

// TestPrivateKeyCountFollowsChanges publishes, replaces, unshares and deletes
// transcripts while the count reads the first one. The result is that of the
// library as it is at the end.
func TestPrivateKeyCountFollowsChanges(t *testing.T) {
	w := newPrivateKeyCountWorld(t)
	if err := database.RunMigrations(w.pool); err != nil {
		t.Fatal(err)
	}
	const withKey, without = "<PRIVATE_KEY>\n{key}\n", "nothing"
	for _, name := range []string{"replaced", "deleted", "made private"} {
		w.add(privateKeyCountTranscript{Name: name, Owner: 1, Visibility: "public", Content: withKey})
	}
	var once sync.Once
	w.objects.onRead = func(reads int) {
		if reads < 3 {
			return // two have been read by now, whichever they are
		}
		once.Do(func() {
			w.add(privateKeyCountTranscript{Name: "published", Owner: 2, Visibility: "shared", Content: withKey})
			w.exec(`DELETE FROM transcripts WHERE id = $1`, w.ids["deleted"])
			w.exec(`UPDATE transcripts SET visibility = 'private' WHERE id = $1`, w.ids["made private"])
			id := w.ids["replaced"]
			descriptor, identity, err := w.store.Write(w.ctx, id, []byte(without))
			if err != nil {
				t.Error(err)
				return
			}
			w.exec(`UPDATE transcripts SET blob_key = $2, wrapped_data_key = $3, content_hash = $4, blob_size_bytes = $5, content_revision = content_revision + 1 WHERE id = $1`,
				id, string(descriptor.ObjectKey()), descriptor.WrappedDEK(), string(identity.Hash()), identity.PlaintextSize())
		})
	}
	out, err := w.count(w.url.String())
	w.requireOutcome("changes during the count", out, err, true,
		"transcripts=3", "checked=3", "with_key_text_public=0", "with_key_text_shared=1", "with_key_text_private=1", "owners_with_key_text=2")
}

// TestPrivateKeyCountStops stops a run with a signal, and lets one meet a
// storage that is down.
func TestPrivateKeyCountStops(t *testing.T) {
	w := newPrivateKeyCountWorld(t)
	if err := database.RunMigrations(w.pool); err != nil {
		t.Fatal(err)
	}
	const stored = 25
	for i := range stored {
		w.add(privateKeyCountTranscript{Name: strconv.Itoa(i), Owner: 1, Visibility: "public", Content: "<PRIVATE_KEY>\n{key}\n"})
	}
	w.objects.onRead = func(reads int) {
		if reads == 4 {
			self, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Error(err)
				return
			}
			if err := self.Signal(os.Interrupt); err != nil {
				t.Error(err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	out, err := w.count(w.url.String())
	w.requireOutcome("a stopped run", out, err, false, "transcripts=25", "checked=3", "not_checked=22", "not_checked_not_reached=22", "with_key_text_public=3")

	w.objects.set(func() {
		w.objects.onRead, w.objects.reads = nil, 0
		for key := range w.objects.objects {
			w.objects.failing[key] = true
		}
	})
	out, err = w.count(w.url.String())
	w.requireOutcome("storage that is down", out, err, false, "checked=0", "not_checked_storage_failed=10", "not_checked_not_reached=15")
	if w.objects.reads != 10 {
		t.Errorf("a storage that is down was asked %d times, want 10", w.objects.reads)
	}
}
