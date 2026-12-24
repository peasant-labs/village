//go:build integration

package handler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/storage"
)

//go:embed testdata/transcript-uploads.yaml
var transcriptUploadsYAML []byte

type uploadCaller string

const (
	uploadCallerOwner     uploadCaller = "owner"
	uploadCallerStranger  uploadCaller = "stranger"
	uploadCallerAnonymous uploadCaller = "anonymous"
)

// uploadOperation is the route a refusal case calls.
type uploadOperation string

const (
	uploadOperationStart    uploadOperation = "start"
	uploadOperationPart     uploadOperation = "part"
	uploadOperationComplete uploadOperation = "complete"
	uploadOperationCancel   uploadOperation = "cancel"
)

// uploadState is what happened to the upload a refusal case names. Empty names
// none.
type uploadState string

const (
	uploadStateNone      uploadState = ""
	uploadStateUnknown   uploadState = "unknown"
	uploadStateMalformed uploadState = "malformed"
	uploadStateOpen      uploadState = "open"
	uploadStateExpired   uploadState = "expired"
	uploadStateCancelled uploadState = "cancelled"
	uploadStatePublished uploadState = "published"
)

// uploadEnd is how an upload ends in a removal case.
type uploadEnd string

const (
	uploadEndPublish       uploadEnd = "publish"
	uploadEndCancel        uploadEnd = "cancel"
	uploadEndExpire        uploadEnd = "expire"
	uploadEndDeleteAccount uploadEnd = "delete account"
)

type uploadRefusalCase struct {
	Name      string          `yaml:"name"`
	As        uploadCaller    `yaml:"as"`
	Operation uploadOperation `yaml:"operation"`
	Upload    uploadState     `yaml:"upload"`
	Number    int             `yaml:"number"`
	Bytes     int             `yaml:"bytes"`
	Body      string          `yaml:"body"`
	Status    int             `yaml:"status"`
	Answer    string          `yaml:"answer"`
}

type uploadRemovalCase struct {
	Name         string    `yaml:"name"`
	End          uploadEnd `yaml:"end"`
	StorageFails bool      `yaml:"storage_fails"`
	Status       int       `yaml:"status"`
}

// uploadRacer is one side of an account deletion that meets a publish.
type uploadRacer string

const (
	uploadRacerPublish  uploadRacer = "publish"
	uploadRacerDeletion uploadRacer = "deletion"
)

type uploadDeletionCase struct {
	Name   string      `yaml:"name"`
	Update bool        `yaml:"update"`
	First  uploadRacer `yaml:"first"`
	Status int         `yaml:"status"`
}

type transcriptUploadsFixture struct {
	Refusals  []uploadRefusalCase  `yaml:"refusals"`
	Removals  []uploadRemovalCase  `yaml:"removals"`
	Deletions []uploadDeletionCase `yaml:"deletions"`
}

var requiredUploadRefusals = []string{
	"start is refused without a session",
	"start says a transcript over the cap is too large",
	"start says a metadata document over the cap is too large",
	"start is refused over the byte limit",
	"a short part is refused",
	"a long part is refused",
	"a stranger cannot send a part",
	"a stranger cannot complete",
	"a stranger cannot cancel",
	"complete is refused while parts are missing",
	"an expired upload takes no part",
	"an expired upload is not published",
	"a cancelled upload takes no part",
	"a published upload is not published again",
	"an unknown upload reads like a stranger's",
}

var requiredUploadRemovals = []string{
	"published",
	"cancelled",
	"cancelled while storage refuses deletions",
	"expired",
	"expired while storage refuses deletions",
	"the account was deleted",
}

var requiredUploadDeletions = []string{
	"a first publish finishes before the deletion",
	"a first publish finds the account gone",
	"an update finishes before the deletion",
	"an update finds the account gone",
}

func loadTranscriptUploadsFixture(t *testing.T) transcriptUploadsFixture {
	t.Helper()
	fixture, err := decodeFixtureDocument[transcriptUploadsFixture](transcriptUploadsYAML)
	if err != nil {
		t.Fatalf("load the transcript uploads fixture: %v", err)
	}
	refusals, removals, deletions := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range fixture.Refusals {
		if c.Name == "" || refusals[c.Name] || c.Status == 0 || c.Answer == "" {
			t.Fatalf("refusal %+v must carry a unique name, a status and an answer", c)
		}
		refusals[c.Name] = true
	}
	for _, c := range fixture.Removals {
		if c.Name == "" || removals[c.Name] {
			t.Fatalf("removal %+v must carry a unique name", c)
		}
		removals[c.Name] = true
	}
	for _, c := range fixture.Deletions {
		if c.Name == "" || deletions[c.Name] || c.Status == 0 || (c.First != uploadRacerPublish && c.First != uploadRacerDeletion) {
			t.Fatalf("deletion %+v must carry a unique name, a status and which side is first", c)
		}
		deletions[c.Name] = true
	}
	for _, name := range requiredUploadDeletions {
		if !deletions[name] {
			t.Fatalf("the transcript uploads fixture no longer contains the deletion %q; restore it", name)
		}
	}
	for _, name := range requiredUploadRefusals {
		if !refusals[name] {
			t.Fatalf("the transcript uploads fixture no longer contains the refusal %q; restore it", name)
		}
	}
	for _, name := range requiredUploadRemovals {
		if !removals[name] {
			t.Fatalf("the transcript uploads fixture no longer contains the removal %q; restore it", name)
		}
	}
	return fixture
}

// uploadObjects is the real object store with the faults a test asks for, and a
// record of every key that reached it.
type uploadObjects struct {
	storage.ObjectStore
	mu         sync.Mutex
	keys       map[storage.ObjectKey]bool
	failPut    bool
	failDelete bool
	readDelay  time.Duration
	// beforePut, when set, runs before the next object is written.
	beforePut func()
	// afterPut, when set, runs once the next object is stored.
	afterPut func()
}

var errUploadTestStorage = errors.New("object storage is away")

func (o *uploadObjects) Put(ctx context.Context, key storage.ObjectKey, body []byte, contentType string) error {
	o.mu.Lock()
	hook, after, fail := o.beforePut, o.afterPut, o.failPut
	o.beforePut, o.afterPut = nil, nil
	o.keys[key] = true
	o.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err := o.ObjectStore.Put(ctx, key, body, contentType); err != nil {
		return err
	}
	if after != nil {
		after()
	}
	if fail {
		// The object landed and the answer was lost: the case a client of any
		// object store has to assume.
		return errUploadTestStorage
	}
	return nil
}

func (o *uploadObjects) Get(ctx context.Context, key storage.ObjectKey) ([]byte, string, error) {
	o.mu.Lock()
	delay := o.readDelay
	o.mu.Unlock()
	time.Sleep(delay)
	return o.ObjectStore.Get(ctx, key)
}

func (o *uploadObjects) Delete(ctx context.Context, key storage.ObjectKey) error {
	o.mu.Lock()
	fail := o.failDelete
	o.mu.Unlock()
	if fail {
		return errUploadTestStorage
	}
	return o.ObjectStore.Delete(ctx, key)
}

func (o *uploadObjects) set(change func(*uploadObjects)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	change(o)
}

type uploadWorld struct {
	t        *testing.T
	pool     *pgxpool.Pool
	objects  *uploadObjects
	h        *Handler
	url      string
	owner    pgtype.UUID
	stranger pgtype.UUID
	tokens   map[uploadCaller]string
}

const uploadTestPartBytes = 100

func newUploadWorld(t *testing.T) *uploadWorld {
	t.Helper()
	ctx := context.Background()
	pool := govTestPool(t)
	t.Cleanup(pool.Close)
	titles, err := redact.NewTitlePipeline()
	if err != nil {
		t.Fatalf("construct the title pipeline: %v", err)
	}
	objects := &uploadObjects{ObjectStore: publishEvidenceObjects(t), keys: map[storage.ObjectKey]bool{}}
	h := &Handler{
		cfg: minimalConfig(), pool: pool, queries: sqlc.New(pool), blobs: publishEvidenceStore(t, objects), titles: titles,
		uploadLimits: &transcriptUploadLimits{
			partBytes: uploadTestPartBytes, openUploads: 3, openBytes: 50_000, lifetime: time.Hour, writeHold: time.Hour, responseWindow: 30 * time.Second,
		},
	}
	routes := chi.NewRouter()
	routes.Route(APIPrefix, func(r chi.Router) {
		h.RegisterPublishRoutes(r)
		h.RegisterTranscriptUploadRoutes(r)
		r.With(h.AuthOptional).Get(MountPattern(schemaRoute.VillageGetTranscriptMetadata), h.GetTranscript)
		r.With(h.AuthRequired).Delete(MountPattern(schemaRoute.VillageDeleteMyAccount), h.DeleteAccount)
	})
	srv := httptest.NewServer(routes)
	t.Cleanup(srv.Close)
	w := &uploadWorld{t: t, pool: pool, objects: objects, h: h, url: srv.URL, tokens: map[uploadCaller]string{}}
	seed := time.Now().UnixNano()
	for caller, id := range map[uploadCaller]*pgtype.UUID{uploadCallerOwner: &w.owner, uploadCallerStranger: &w.stranger} {
		name := "upload-" + string(caller) + "-" + uuid.NewString()[:8]
		seed++
		*id = pullInsertUser(t, ctx, pool, seed, name)
		token, err := auth.CreateToken(h.cfg.JWTSecret, uuidFromPg(*id), name)
		if err != nil {
			t.Fatalf("sign the %s's session: %v", caller, err)
		}
		w.tokens[caller] = token
	}
	t.Cleanup(func() {
		cleanupOwners(t, context.Background(), pool, w.owner, w.stranger)
		objects.set(func(o *uploadObjects) { o.failDelete = false })
		if err := h.sweepTranscriptUploads(context.Background()); err != nil {
			t.Errorf("sweep the test's uploads: %v", err)
		}
	})
	return w
}

func (w *uploadWorld) request(as uploadCaller, method schemaRoute.Method, path string, body io.Reader) (int, []byte) {
	w.t.Helper()
	req, err := http.NewRequest(method.String(), w.url+path, body)
	if err != nil {
		w.t.Fatal(err)
	}
	if token := w.tokens[as]; token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatalf("read the answer of %s %s: %v", method, path, err)
	}
	return resp.StatusCode, answer
}

func mustPath(t *testing.T) func(string, error) string {
	return func(path string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
}

// testUpload is one publish as a client holds it: the two documents one after
// the other, and the upload Village opened for them.
type testUpload struct {
	id        string
	documents []byte
	localID   string
	content   []byte
}

func (u testUpload) parts() int {
	return (len(u.documents) + uploadTestPartBytes - 1) / uploadTestPartBytes
}

func (u testUpload) part(number int) []byte {
	start := (number - 1) * uploadTestPartBytes
	return u.documents[start:min(start+uploadTestPartBytes, len(u.documents))]
}

func (w *uploadWorld) start(localID, text string) testUpload {
	w.t.Helper()
	content, err := json.Marshal([]map[string]string{{"role": "user", "content": text}})
	if err != nil {
		w.t.Fatal(err)
	}
	metadata, err := json.Marshal(publishEvidenceRequest(localID, content, "peasant 1.0.0"))
	if err != nil {
		w.t.Fatal(err)
	}
	u := testUpload{documents: append(metadata, content...), localID: localID, content: content}
	status, answer := w.request(uploadCallerOwner, schemaRoute.VillageStartTranscriptUpload.Method(), schemaRoute.VillageStartTranscriptUpload.Pattern(),
		strings.NewReader(fmt.Sprintf(`{"metadataBytes":%d,"transcriptBytes":%d}`, len(metadata), len(content))))
	var started schema.VillageTranscriptUpload
	if status != http.StatusCreated || json.Unmarshal(answer, &started) != nil || started.Validate() != nil {
		w.t.Fatalf("start = %d %s, want 201 with an upload", status, answer)
	}
	if started.PartBytes != uploadTestPartBytes {
		w.t.Fatalf("partBytes = %d, want %d", started.PartBytes, uploadTestPartBytes)
	}
	u.id = string(started.UploadID)
	return u
}

func (w *uploadWorld) put(u testUpload, number int, body []byte) (int, []byte) {
	w.t.Helper()
	return w.request(uploadCallerOwner, schemaRoute.VillagePutTranscriptUploadPart.Method(), mustPath(w.t)(schemaRoute.VillagePutTranscriptUploadPartPath(u.id, number)), bytes.NewReader(body))
}

func (w *uploadWorld) mustPut(u testUpload, number int) {
	w.t.Helper()
	if status, answer := w.put(u, number, u.part(number)); status != http.StatusNoContent || len(answer) != 0 {
		w.t.Fatalf("part %d = %d %s, want an empty 204", number, status, answer)
	}
}

func (w *uploadWorld) complete(u testUpload) (int, []byte) {
	w.t.Helper()
	return w.request(uploadCallerOwner, schemaRoute.VillageCompleteTranscriptUpload.Method(), mustPath(w.t)(schemaRoute.VillageCompleteTranscriptUploadPath(u.id)), nil)
}

func (w *uploadWorld) cancel(u testUpload) (int, []byte) {
	w.t.Helper()
	return w.request(uploadCallerOwner, schemaRoute.VillageCancelTranscriptUpload.Method(), mustPath(w.t)(schemaRoute.VillageCancelTranscriptUploadPath(u.id)), nil)
}

// publish sends every part, completes the upload and returns the receipt.
func (w *uploadWorld) publish(u testUpload, want int) schema.AuthoritativePublishResponse {
	w.t.Helper()
	for number := 1; number <= u.parts(); number++ {
		w.mustPut(u, number)
	}
	status, answer := w.complete(u)
	return w.receipt(status, answer, want)
}

func (w *uploadWorld) receipt(status int, answer []byte, want int) schema.AuthoritativePublishResponse {
	w.t.Helper()
	var receipt schema.AuthoritativePublishResponse
	if status != want || json.Unmarshal(answer, &receipt) != nil {
		w.t.Fatalf("complete = %d %s, want %d with a receipt", status, answer, want)
	}
	if err := receipt.Validate(); err != nil {
		w.t.Fatalf("the receipt is incomplete: %v", err)
	}
	return receipt
}

func (w *uploadWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *uploadWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// partKeys are the objects the upload's rows name.
func (w *uploadWorld) partKeys(u testUpload) []string {
	w.t.Helper()
	rows, err := w.pool.Query(context.Background(), `SELECT object_key FROM transcript_upload_parts WHERE upload_id = $1 ORDER BY number, object_key`, u.id)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			w.t.Fatal(err)
		}
		keys = append(keys, key)
	}
	if rows.Err() != nil {
		w.t.Fatal(rows.Err())
	}
	return keys
}

// assertGone proves the upload left nothing: no row, and no object that ever
// reached storage except the ones a transcript owns.
func (w *uploadWorld) assertGone(u testUpload) {
	w.t.Helper()
	if n := w.count(`SELECT count(*) FROM transcript_uploads WHERE id = $1`, u.id); n != 0 {
		w.t.Fatalf("the upload row is still there")
	}
	if keys := w.partKeys(u); len(keys) != 0 {
		w.t.Fatalf("part rows are still there: %v", keys)
	}
	w.assertNoStrayObjects()
}

// assertNoStrayObjects proves that every object this test wrote is gone or is
// named by a row.
func (w *uploadWorld) assertNoStrayObjects() {
	w.t.Helper()
	ctx := context.Background()
	w.objects.mu.Lock()
	keys := make([]string, 0, len(w.objects.keys))
	for key := range w.objects.keys {
		keys = append(keys, string(key))
	}
	w.objects.mu.Unlock()
	for _, key := range keys {
		named := w.count(`SELECT (SELECT count(*) FROM transcripts WHERE blob_key = $1 OR publish_metadata_key = $1) + (SELECT count(*) FROM transcript_upload_parts WHERE object_key = $1)`, key)
		if named == 0 && objectExists(w.t, ctx, w.objects.ObjectStore, key) {
			w.t.Fatalf("an object no row names is still in storage")
		}
	}
}

func (w *uploadWorld) transcripts() int {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM transcripts WHERE owner_id = $1`, w.owner)
}

func (w *uploadWorld) expire(u testUpload) {
	w.t.Helper()
	w.exec(`UPDATE transcript_uploads SET created_at = now() - interval '1 hour' WHERE id = $1`, u.id)
}

func (w *uploadWorld) sweep() error { return w.h.sweepTranscriptUploads(context.Background()) }

func TestTranscriptUploadRefusals(t *testing.T) {
	w := newUploadWorld(t)
	for _, c := range loadTranscriptUploadsFixture(t).Refusals {
		t.Run(c.Name, func(t *testing.T) {
			w := *w
			w.t = t
			u := testUpload{id: uuid.NewString()}
			switch c.Upload {
			case uploadStateNone, uploadStateUnknown:
			case uploadStateMalformed:
				u.id = "not-an-id"
			case uploadStateOpen, uploadStateExpired, uploadStateCancelled, uploadStatePublished:
				u = w.start(uuid.NewString(), "refusal "+strings.Repeat("x", 200))
				w.mustPut(u, 2)
				defer w.cancel(u)
			default:
				t.Fatalf("unknown upload state %q", c.Upload)
			}
			switch c.Upload {
			case uploadStateExpired:
				w.expire(u)
			case uploadStateCancelled:
				if status, answer := w.cancel(u); status != http.StatusNoContent {
					t.Fatalf("cancel = %d %s, want 204", status, answer)
				}
			case uploadStatePublished:
				w.publish(u, http.StatusCreated)
			}
			before, transcripts := w.partKeys(u2(u)), w.transcripts()

			var status int
			var answer []byte
			switch c.Operation {
			case uploadOperationStart:
				status, answer = w.request(c.As, schemaRoute.VillageStartTranscriptUpload.Method(), schemaRoute.VillageStartTranscriptUpload.Pattern(), strings.NewReader(c.Body))
			case uploadOperationPart:
				path := strings.NewReplacer("{id}", u.id, "{number}", strconv.Itoa(c.Number)).Replace(schemaRoute.VillagePutTranscriptUploadPart.Pattern())
				status, answer = w.request(c.As, schemaRoute.VillagePutTranscriptUploadPart.Method(), path, bytes.NewReader(make([]byte, uploadTestPartBytes+c.Bytes)))
			case uploadOperationComplete:
				path := strings.Replace(schemaRoute.VillageCompleteTranscriptUpload.Pattern(), "{id}", u.id, 1)
				status, answer = w.request(c.As, schemaRoute.VillageCompleteTranscriptUpload.Method(), path, nil)
			case uploadOperationCancel:
				path := strings.Replace(schemaRoute.VillageCancelTranscriptUpload.Pattern(), "{id}", u.id, 1)
				status, answer = w.request(c.As, schemaRoute.VillageCancelTranscriptUpload.Method(), path, nil)
			default:
				t.Fatalf("unknown operation %q", c.Operation)
			}
			var refusal schema.VillageErrorResponse
			if status != c.Status || json.Unmarshal(answer, &refusal) != nil || !strings.Contains(refusal.Error, c.Answer) {
				t.Fatalf("answer = %d %s, want %d with %q", status, answer, c.Status, c.Answer)
			}
			if after := w.partKeys(u2(u)); strings.Join(after, " ") != strings.Join(before, " ") {
				t.Fatalf("a refused request changed the stored parts from %v to %v", before, after)
			}
			if after := w.transcripts(); after != transcripts {
				t.Fatalf("a refused request changed the owner's transcripts from %d to %d", transcripts, after)
			}
			w.assertNoStrayObjects()
		})
	}
}

// u2 keeps a malformed id out of a query on a UUID column.
func u2(u testUpload) testUpload {
	if _, err := uuid.Parse(u.id); err != nil {
		u.id = uuid.Nil.String()
	}
	return u
}

// TestTranscriptUploadPublishesPrivately walks one publish the way a client with
// a bad connection sends it: parts out of order, one sent twice, a complete
// that is too early. Until the last step nothing is a transcript. After it, the
// transcript is private: no collective was named, so only its owner reads it.
func TestTranscriptUploadPublishesPrivately(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "sent in parts "+strings.Repeat("y", 300))
	if u.parts() < 4 {
		t.Fatalf("the upload has %d parts, too few for this test", u.parts())
	}
	for number := u.parts(); number > 1; number-- {
		w.mustPut(u, number)
	}
	first := w.partKeys(u)
	w.mustPut(u, 2)
	second := w.partKeys(u)
	if len(second) != len(first) || second[0] == first[0] {
		t.Fatalf("sending part 2 again left keys %v, want one new key in place of %q", second, first[0])
	}

	status, answer := w.complete(u)
	if status != http.StatusPreconditionFailed || !strings.Contains(string(answer), "1 of ") {
		t.Fatalf("an early complete = %d %s, want 412 naming one missing part", status, answer)
	}
	if n := w.transcripts(); n != 0 {
		t.Fatalf("a half-sent upload made %d transcripts", n)
	}

	w.mustPut(u, 1)
	status, answer = w.complete(u)
	receipt := w.receipt(status, answer, http.StatusCreated)
	if receipt.Visibility != schema.VisibilityPrivate || receipt.ContentHash != schema.ComputeTranscriptContentHash(u.content) || !receipt.Created {
		t.Fatalf("receipt = %+v, want a created private transcript with the sent content", receipt)
	}
	var stored string
	if err := w.pool.QueryRow(context.Background(), `SELECT visibility FROM transcripts WHERE id = $1`, string(receipt.TranscriptID)).Scan(&stored); err != nil || stored != dbVisibilityPrivate {
		t.Fatalf("stored visibility = %q (%v), want private", stored, err)
	}
	path := mustPath(t)(schemaRoute.VillageGetTranscriptMetadataPath(string(receipt.TranscriptID)))
	for caller, want := range map[uploadCaller]int{uploadCallerOwner: http.StatusOK, uploadCallerStranger: http.StatusNotFound, uploadCallerAnonymous: http.StatusNotFound} {
		if status, answer := w.request(caller, schemaRoute.VillageGetTranscriptMetadata.Method(), path, nil); status != want {
			t.Fatalf("%s reads the transcript = %d %s, want %d", caller, status, answer, want)
		}
	}
	if err := w.sweep(); err != nil {
		t.Fatal(err)
	}
	w.assertGone(u)
}

// TestTranscriptUploadReplacesLikeOneRequest publishes a session in one request,
// opens it, and sends a new version in parts. The transcript is the same one and
// keeps the readers it had.
func TestTranscriptUploadReplacesLikeOneRequest(t *testing.T) {
	w := newUploadWorld(t)
	localID := uuid.NewString()
	content := []byte(`[{"role":"user","content":"first version"}]`)
	answer := publishEvidencePost(t, w.h, &AuthUser{ID: uuidFromPg(w.owner), Username: "upload-owner"}, publishEvidenceRequest(localID, content, ""), content)
	created := w.receipt(answer.Code, answer.Body.Bytes(), http.StatusCreated)
	execAsSystem(t, context.Background(), w.pool, `UPDATE transcripts SET visibility = 'public' WHERE id = $1`, string(created.TranscriptID))

	u := w.start(localID, "second version")
	updated := w.publish(u, http.StatusOK)
	if updated.TranscriptID != created.TranscriptID || updated.Visibility != schema.VisibilityPublic || updated.Created {
		t.Fatalf("receipt = %+v, want the same transcript, still public", updated)
	}
	if n := w.transcripts(); n != 1 {
		t.Fatalf("the owner has %d transcripts, want 1", n)
	}
}

// TestTranscriptUploadCancelWinsOverARunningComplete cancels an update while its
// publish is running, after the parts were read back. A cancel that answered 204
// has to hold: the public transcript keeps its content and its readers.
func TestTranscriptUploadCancelWinsOverARunningComplete(t *testing.T) {
	w := newUploadWorld(t)
	localID := uuid.NewString()
	content := []byte(`[{"role":"user","content":"first version"}]`)
	answer := publishEvidencePost(t, w.h, &AuthUser{ID: uuidFromPg(w.owner), Username: "upload-owner"}, publishEvidenceRequest(localID, content, ""), content)
	created := w.receipt(answer.Code, answer.Body.Bytes(), http.StatusCreated)
	execAsSystem(t, context.Background(), w.pool, `UPDATE transcripts SET visibility = 'public' WHERE id = $1`, string(created.TranscriptID))

	u := w.start(localID, "changed my mind")
	for number := 1; number <= u.parts(); number++ {
		w.mustPut(u, number)
	}
	// The next object written is the publish's own, not a part.
	w.objects.set(func(o *uploadObjects) {
		o.beforePut = func() {
			if status, answer := w.cancel(u); status != http.StatusNoContent {
				t.Errorf("cancel = %d %s, want 204", status, answer)
			}
		}
	})
	if status, answer := w.complete(u); status != http.StatusNotFound {
		t.Fatalf("complete = %d %s, want 404", status, answer)
	}
	if n := w.count(`SELECT count(*) FROM transcripts WHERE id = $1 AND visibility = 'public' AND content_hash = $2`, string(created.TranscriptID), string(created.ContentHash)); n != 1 {
		t.Fatal("the cancelled publish changed the transcript")
	}
	if err := w.sweep(); err != nil {
		t.Fatal(err)
	}
	w.assertGone(u)
}

// TestTranscriptUploadCompletesOnce completes one upload several times at once,
// as a client does that lost an answer. One publishes and the others find no
// upload.
func TestTranscriptUploadCompletesOnce(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "completed at once")
	for number := 1; number <= u.parts(); number++ {
		w.mustPut(u, number)
	}
	statuses := make(chan int, 4)
	var group sync.WaitGroup
	for range cap(statuses) {
		group.Add(1)
		go func() {
			defer group.Done()
			status, _ := w.complete(u)
			statuses <- status
		}()
	}
	group.Wait()
	close(statuses)
	got := map[int]int{}
	for status := range statuses {
		got[status]++
	}
	if got[http.StatusCreated] != 1 || got[http.StatusNotFound] != cap(statuses)-1 {
		t.Fatalf("answers = %v, want one 201 and the rest 404", got)
	}
}

// TestTranscriptUploadRefusedByThePublishStaysOpen sends documents the publish
// refuses, because their hash does not match. The refusal is the publish's own,
// and sending the right parts again publishes the same upload.
func TestTranscriptUploadRefusedByThePublishStaysOpen(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "changed on the way")
	changed := u
	changed.documents = bytes.Replace(u.documents, []byte("the way"), []byte("the sea"), 1)
	if bytes.Equal(changed.documents, u.documents) {
		t.Fatal("the test did not change the transcript")
	}
	for number := 1; number <= u.parts(); number++ {
		w.mustPut(changed, number)
	}
	if status, answer := w.complete(u); status != http.StatusUnprocessableEntity || !strings.Contains(string(answer), "content hash does not match") {
		t.Fatalf("complete = %d %s, want the publish's 422", status, answer)
	}
	if n := w.transcripts(); n != 0 {
		t.Fatalf("a refused publish made %d transcripts", n)
	}
	w.publish(u, http.StatusCreated)
}

func TestTranscriptUploadRemovals(t *testing.T) {
	for _, c := range loadTranscriptUploadsFixture(t).Removals {
		t.Run(c.Name, func(t *testing.T) {
			w := newUploadWorld(t)
			// Another account's open upload must survive all of this.
			other := *w
			other.owner, other.tokens = w.stranger, map[uploadCaller]string{uploadCallerOwner: w.tokens[uploadCallerStranger]}
			kept := other.start(uuid.NewString(), "somebody else's")
			other.mustPut(kept, 1)

			u := w.start(uuid.NewString(), "going away")
			for number := 1; number <= u.parts(); number++ {
				w.mustPut(u, number)
			}
			w.objects.set(func(o *uploadObjects) { o.failDelete = c.StorageFails })
			var status int
			var answer []byte
			switch c.End {
			case uploadEndPublish:
				status, answer = w.complete(u)
			case uploadEndCancel:
				status, answer = w.cancel(u)
			case uploadEndExpire:
				w.expire(u)
			case uploadEndDeleteAccount:
				status, answer = w.request(uploadCallerOwner, schemaRoute.VillageDeleteMyAccount.Method(), schemaRoute.VillageDeleteMyAccount.Pattern(), nil)
			default:
				t.Fatalf("unknown end %q", c.End)
			}
			if status != c.Status {
				t.Fatalf("%s = %d %s, want %d", c.End, status, answer, c.Status)
			}
			if c.StorageFails {
				if err := w.sweep(); err == nil {
					t.Fatal("a sweep that could not delete reported success")
				}
				if keys := w.partKeys(u); len(keys) != u.parts() {
					t.Fatalf("%d part rows are left, want all %d: a row is the only record of its object", len(keys), u.parts())
				}
				w.objects.set(func(o *uploadObjects) { o.failDelete = false })
			}
			if err := w.sweep(); err != nil {
				t.Fatal(err)
			}
			w.assertGone(u)
			if keys := w.partKeys(kept); len(keys) != 1 || !objectExists(t, context.Background(), w.objects.ObjectStore, keys[0]) {
				t.Fatalf("another account's open upload lost its part: %v", keys)
			}
		})
	}
}

// TestTranscriptUploadMeetsAccountDeletion runs an account deletion while a
// publish of the same account finishes. A lock on the transcripts table holds
// the first side in the middle of its transaction until the second one waits
// too, so both always overlap. Neither may end in a deadlock.
func TestTranscriptUploadMeetsAccountDeletion(t *testing.T) {
	for _, c := range loadTranscriptUploadsFixture(t).Deletions {
		t.Run(c.Name, func(t *testing.T) {
			w := newUploadWorld(t)
			localID := uuid.NewString()
			// The deletion takes the transcripts and leaves their audit rows.
			var published []pgtype.UUID
			defer func() { purgeAuditRows(t, context.Background(), w.pool, published) }()
			record := func(receipt schema.AuthoritativePublishResponse) {
				published = append(published, toPgUUID(uuid.MustParse(string(receipt.TranscriptID))))
			}
			if c.Update {
				record(w.publish(w.start(localID, "the first copy"), http.StatusCreated))
			}
			u := w.start(localID, "finishing")
			for number := 1; number <= u.parts(); number++ {
				w.mustPut(u, number)
			}

			ctx := context.Background()
			gate, err := w.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = gate.Rollback(ctx) }()
			// Readers and row locks pass; an insert, an update or a delete waits.
			if _, err := gate.Exec(ctx, `LOCK TABLE transcripts IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				t.Fatal(err)
			}
			type result struct {
				status int
				answer []byte
			}
			sides := map[uploadRacer]func() (int, []byte){
				uploadRacerPublish: func() (int, []byte) { return w.complete(u) },
				uploadRacerDeletion: func() (int, []byte) {
					return w.request(uploadCallerOwner, schemaRoute.VillageDeleteMyAccount.Method(), schemaRoute.VillageDeleteMyAccount.Pattern(), nil)
				},
			}
			second := uploadRacerPublish
			if c.First == uploadRacerPublish {
				second = uploadRacerDeletion
			}
			results := map[uploadRacer]chan result{uploadRacerPublish: make(chan result, 1), uploadRacerDeletion: make(chan result, 1)}
			for waiting, side := range []uploadRacer{c.First, second} {
				go func() {
					status, answer := sides[side]()
					results[side] <- result{status, answer}
				}()
				w.awaitBlockedBehind(gate.Conn().PgConn().PID(), waiting+1)
			}
			if err := gate.Rollback(ctx); err != nil {
				t.Fatal(err)
			}

			if deleted := <-results[uploadRacerDeletion]; deleted.status != http.StatusOK {
				t.Errorf("account deletion = %d %s, want 200", deleted.status, deleted.answer)
			}
			finished := <-results[uploadRacerPublish]
			if finished.status != c.Status {
				t.Errorf("publish = %d %s, want %d", finished.status, finished.answer, c.Status)
			}
			if finished.status < http.StatusBadRequest {
				record(w.receipt(finished.status, finished.answer, finished.status))
			}
			if n := w.count(`SELECT count(*) FROM users WHERE id = $1`, w.owner); n != 0 {
				t.Error("the account is still there")
			}
			if n := w.transcripts(); n != 0 {
				t.Errorf("the account left %d transcripts", n)
			}
			if err := w.sweep(); err != nil {
				t.Fatal(err)
			}
			if n := w.count(`SELECT count(*) FROM transcript_uploads WHERE id = $1`, u.id); n != 0 {
				t.Error("the upload row is still there")
			}
			if keys := w.partKeys(u); len(keys) != 0 {
				t.Errorf("part rows are still there: %v", keys)
			}
		})
	}
}

// awaitBlockedBehind waits until count sessions wait for a lock of the session
// pid, directly or behind one another.
func (w *uploadWorld) awaitBlockedBehind(pid uint32, count int) {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		blocked := w.count(`WITH RECURSIVE behind(pid) AS (
			SELECT $1::int
			UNION
			SELECT a.pid FROM pg_stat_activity a JOIN behind b ON b.pid = ANY(pg_blocking_pids(a.pid))
		) SELECT count(*) - 1 FROM behind`, int32(pid))
		if blocked >= count {
			return
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("%d sessions wait behind the gate, want %d", blocked, count)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestTranscriptUploadPartStorageFailure loses the answer of an object write.
// The part does not count and sending it again works. Its row stays although the
// object was deleted, because a write whose answer was lost can still land. The
// sweep deletes both once that is over, while the upload is still open.
func TestTranscriptUploadPartStorageFailure(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "storage failure")
	w.objects.set(func(o *uploadObjects) { o.failPut = true })
	if status, answer := w.put(u, 1, u.part(1)); status != http.StatusServiceUnavailable {
		t.Fatalf("part = %d %s, want 503", status, answer)
	}
	w.objects.set(func(o *uploadObjects) { o.failPut = false })
	lost := w.partKeys(u)
	if len(lost) != 1 || objectExists(t, context.Background(), w.objects.ObjectStore, lost[0]) {
		t.Fatalf("a failed part left rows %v, want one row whose object is gone", lost)
	}
	if err := w.objects.ObjectStore.Put(context.Background(), storage.ObjectKey(lost[0]), []byte("landed late"), "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	w.mustPut(u, 1)
	w.exec(`UPDATE transcript_upload_parts SET created_at = now() - interval '1 hour' WHERE upload_id = $1`, u.id)
	if err := w.sweep(); err != nil {
		t.Fatal(err)
	}
	if keys := w.partKeys(u); len(keys) != 1 || keys[0] == lost[0] {
		t.Fatalf("the sweep left rows %v, want only the part that arrived", keys)
	}
	w.assertNoStrayObjects()
	w.publish(u, http.StatusCreated)
}

// TestTranscriptUploadPartOutlivesItsClient hangs up right after the object is
// stored. The part still counts, so a client that hangs up on purpose cannot
// leave objects its limits do not see.
func TestTranscriptUploadPartOutlivesItsClient(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "hung up")
	upload, err := w.h.queries.GetOpenTranscriptUpload(context.Background(), sqlc.GetOpenTranscriptUploadParams{ID: toPgUUID(uuid.MustParse(u.id)), OwnerID: w.owner, Lifetime: pgInterval(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		ctx, hangUp := context.WithCancel(context.Background())
		w.objects.set(func(o *uploadObjects) { o.afterPut = hangUp })
		if stored, err := w.h.storeTranscriptUploadPart(ctx, upload, 1, u.part(1)); err != nil || !stored {
			t.Fatalf("stored = %t, %v, want the part to count", stored, err)
		}
	}
	if keys := w.partKeys(u); len(keys) != 1 {
		t.Fatalf("three copies of one part left rows %v, want one", keys)
	}
	w.assertNoStrayObjects()
}

// TestTranscriptUploadCancelledWhileAPartArrives cancels between a part's row
// and its object. The part finds its upload gone and removes its own object.
func TestTranscriptUploadCancelledWhileAPartArrives(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "cancelled meanwhile")
	w.objects.set(func(o *uploadObjects) {
		o.beforePut = func() {
			if status, answer := w.cancel(u); status != http.StatusNoContent {
				t.Errorf("cancel = %d %s, want 204", status, answer)
			}
		}
	})
	if status, answer := w.put(u, 1, u.part(1)); status != http.StatusNotFound {
		t.Fatalf("part = %d %s, want 404", status, answer)
	}
	if err := w.sweep(); err != nil {
		t.Fatal(err)
	}
	w.assertGone(u)
}

// TestTranscriptUploadSweepWaitsForAPartInFlight leaves a part the way a crash
// does: its row says it is not stored. The sweep keeps it while the request
// that sent it could still be running, and removes it afterwards.
func TestTranscriptUploadSweepWaitsForAPartInFlight(t *testing.T) {
	w := newUploadWorld(t)
	u := w.start(uuid.NewString(), "crashed")
	w.objects.set(func(o *uploadObjects) { o.failPut, o.failDelete = true, true })
	if status, answer := w.put(u, 1, u.part(1)); status != http.StatusServiceUnavailable {
		t.Fatalf("part = %d %s, want 503", status, answer)
	}
	w.objects.set(func(o *uploadObjects) { o.failPut, o.failDelete = false, false })
	w.expire(u)
	if err := w.sweep(); err != nil {
		t.Fatal(err)
	}
	if keys := w.partKeys(u); len(keys) != 1 {
		t.Fatalf("the sweep took a part that may still be arriving: %v", keys)
	}
	w.exec(`UPDATE transcript_upload_parts SET created_at = now() - interval '1 hour' WHERE upload_id = $1`, u.id)
	if err := w.sweep(); err != nil {
		t.Fatal(err)
	}
	w.assertGone(u)
}

// TestTranscriptUploadLimitHoldsUnderConcurrentStarts starts more uploads at
// once than an account may have.
func TestTranscriptUploadLimitHoldsUnderConcurrentStarts(t *testing.T) {
	w := newUploadWorld(t)
	statuses := make(chan int, 8)
	var group sync.WaitGroup
	for range cap(statuses) {
		group.Add(1)
		go func() {
			defer group.Done()
			status, _ := w.request(uploadCallerOwner, schemaRoute.VillageStartTranscriptUpload.Method(), schemaRoute.VillageStartTranscriptUpload.Pattern(), strings.NewReader(`{"metadataBytes":1,"transcriptBytes":1}`))
			statuses <- status
		}()
	}
	group.Wait()
	close(statuses)
	got := map[int]int{}
	for status := range statuses {
		got[status]++
	}
	if limit := int(w.h.uploadLimits.openUploads); got[http.StatusCreated] != limit || got[http.StatusTooManyRequests] != cap(statuses)-limit {
		t.Fatalf("answers = %v, want %d created and the rest 429", got, limit)
	}
}

// TestTranscriptUploadCompleteOutlivesOneResponseWindow reads the parts back
// slower than the server's own deadlines allow for a whole request. Each part is
// progress, so the publish still answers.
func TestTranscriptUploadCompleteOutlivesOneResponseWindow(t *testing.T) {
	w := newUploadWorld(t)
	w.h.uploadLimits.responseWindow = 5 * time.Second
	routes := chi.NewRouter()
	// The router gives every request a read deadline this way. When it passes on
	// a request with no body, the server cancels the request.
	routes.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if err := http.NewResponseController(rw).SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Errorf("set the read deadline: %v", err)
			}
			next.ServeHTTP(rw, r)
		})
	})
	routes.Route(APIPrefix, w.h.RegisterTranscriptUploadRoutes)
	srv := httptest.NewUnstartedServer(routes)
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	defer srv.Close()
	u := w.start(uuid.NewString(), "slow storage "+strings.Repeat("z", 200))
	for number := 1; number <= u.parts(); number++ {
		w.mustPut(u, number)
	}
	w.objects.set(func(o *uploadObjects) { o.readDelay = 1500 * time.Millisecond / time.Duration(u.parts()) })
	w.url = srv.URL
	began := time.Now()
	status, answer := w.complete(u)
	w.receipt(status, answer, http.StatusCreated)
	if took := time.Since(began); took < time.Second {
		t.Fatalf("the complete took %s, too fast to prove anything", took)
	}
}
