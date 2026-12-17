//go:build integration

package handler

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/middleware"
)

// pacedReader delivers bytes at no faster than bitsPerSecond, modeling a client
// on a shaped link.
type pacedReader struct {
	r             io.Reader
	bitsPerSecond int64
	start         time.Time
	sent          int64
}

func (p *pacedReader) Read(dst []byte) (int, error) {
	if p.start.IsZero() {
		p.start = time.Now()
	}
	if len(dst) > 32*1024 {
		dst = dst[:32*1024]
	}
	n, err := p.r.Read(dst)
	if n > 0 {
		p.sent += int64(n)
		due := p.start.Add(time.Duration(p.sent * 8 * int64(time.Second) / p.bitsPerSecond))
		if wait := time.Until(due); wait > 0 {
			time.Sleep(wait)
		}
	}
	return n, err
}

// shaperPublishBody builds a multipart publish request with valid metadata and
// a structurally incomplete transcript file padded to transcriptBytes.
func shaperPublishBody(t *testing.T, transcriptBytes int) (io.Reader, string) {
	t.Helper()
	buf := &bytes.Buffer{}
	writer := multipart.NewWriter(buf)
	field, err := writer.CreateFormField("metadata")
	if err != nil {
		t.Fatalf("create metadata field: %v", err)
	}
	if _, err := field.Write([]byte(publishLimitValidMetadata(t))); err != nil {
		t.Fatalf("write metadata field: %v", err)
	}
	part, err := writer.CreateFormFile("transcript_file", "transcript.jsonl")
	if err != nil {
		t.Fatalf("create transcript part: %v", err)
	}
	if _, err := part.Write([]byte(`{"harness":"claude-code","turns":[`)); err != nil {
		t.Fatalf("write transcript prefix: %v", err)
	}
	filler := &publishLimitFiller{remaining: int64(transcriptBytes), b: ' '}
	if _, err := io.Copy(part, filler); err != nil {
		t.Fatalf("write transcript filler: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return buf, writer.Boundary()
}

// assertIncompleteTranscriptRefused pins the exact post-parse response for the
// known incomplete transcript used by the shaper tests: the body must parse
// fully and reach content validation, which answers 409, never 408/413 or a
// malformed-form 400.
func assertIncompleteTranscriptRefused(t *testing.T, status int, responseBody []byte) {
	t.Helper()
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %q", status, responseBody)
	}
	if !strings.Contains(string(responseBody), "uploaded transcript content could not be decoded") {
		t.Fatalf("409 body does not name the content validation refusal: %q", responseBody)
	}
	if strings.Contains(string(responseBody), "Invalid multipart form") || strings.Contains(string(responseBody), "timed out") {
		t.Fatalf("body did not finish parsing: status=%d body=%q", status, responseBody)
	}
}

// newMountedPublishHarness mounts the production publish routes behind the
// production request logger, the APIPrefix group, and session auth with a
// signed test token, so tests observe the route, middleware and handler a
// publishing client reaches.
func newMountedPublishHarness(t *testing.T, writeTimeout time.Duration, extraMiddleware ...func(http.Handler) http.Handler) (*httptest.Server, string) {
	t.Helper()
	ownerID := uuid.New()
	q := &mockQuerier{
		getUserByID: func(_ context.Context, id pgtype.UUID) (sqlc.User, error) {
			return sqlc.User{ID: id}, nil
		},
	}
	h := newTestHandler(q, nil)
	routes := chi.NewRouter()
	routes.Use(middleware.RequestLogger(log.New(io.Discard, "", 0)))
	for _, mw := range extraMiddleware {
		routes.Use(mw)
	}
	routes.Route(APIPrefix, h.RegisterPublishRoutes)
	srv := httptest.NewUnstartedServer(routes)
	srv.Config.WriteTimeout = writeTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	token, err := auth.CreateToken(h.cfg.JWTSecret, ownerID, "publish-owner")
	if err != nil {
		t.Fatalf("sign the publish session token: %v", err)
	}
	return srv, token
}

func newPublishDeadlineServer(t *testing.T, limits publishBodyLimits, next http.HandlerFunc) *httptest.Server {
	t.Helper()
	pattern := schemaRoute.VillagePublishTranscript.Pattern()
	mux := http.NewServeMux()
	mux.Handle(pattern, publishBodyReadDeadlineWith(limits)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(withTestUser(r.Context()))
		next.ServeHTTP(w, r)
	})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestPublishBodySurvivesTenMbitShaper sends the acceptance-sized 35.86 MB body
// through a 10 Mbit shaper over the mounted production chain. Its transfer
// exceeds the former 15 s global ReadTimeout; it must reach content validation
// and return the exact 409 refusal rather than being cut off mid-body.
func TestPublishBodySurvivesTenMbitShaper(t *testing.T) {
	srv, token := newMountedPublishHarness(t, 0)

	body, boundary := shaperPublishBody(t, 35_860_000)
	req, err := http.NewRequest(http.MethodPost, srv.URL+schemaRoute.VillagePublishTranscript.Pattern(), &pacedReader{r: body, bitsPerSecond: 10_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Authorization", "Bearer "+token)

	started := time.Now()
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("publish through 10 Mbit shaper failed: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	elapsed := time.Since(started)
	if elapsed <= 15*time.Second {
		t.Fatalf("shaped upload finished in %s, expected more than the former 15s ReadTimeout", elapsed)
	}
	assertIncompleteTranscriptRefused(t, resp.StatusCode, responseBody)
}

// TestPublishBodySurvivesOneMbitShaper sends a body slowly at the documented
// minimum supported rate for longer than the former 15 s cap; steady progress
// must keep the per-read deadline alive and reach the same exact 409 refusal.
func TestPublishBodySurvivesOneMbitShaper(t *testing.T) {
	srv, token := newMountedPublishHarness(t, 0)

	body, boundary := shaperPublishBody(t, 2<<20)
	req, err := http.NewRequest(http.MethodPost, srv.URL+schemaRoute.VillagePublishTranscript.Pattern(), &pacedReader{r: body, bitsPerSecond: 1_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Authorization", "Bearer "+token)

	started := time.Now()
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("publish through 1 Mbit shaper failed: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	elapsed := time.Since(started)
	if elapsed <= 15*time.Second {
		t.Fatalf("1 Mbit upload finished in %s, expected more than the former 15s ReadTimeout", elapsed)
	}
	assertIncompleteTranscriptRefused(t, resp.StatusCode, responseBody)
}

// TestPublishBodyMountedProductionChainCutsIdleStall drives the real
// RegisterPublishRoutes through the production logger, APIPrefix group and auth
// with the production 30 s idle deadline: a stalled body must get 408 with the
// accurate message, never hang or blame the multipart form.
func TestPublishBodyMountedProductionChainCutsIdleStall(t *testing.T) {
	srv, token := newMountedPublishHarness(t, 0)
	pattern := schemaRoute.VillagePublishTranscript.Pattern()

	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	conn, err := net.Dial("tcp", parsed.Host)
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.Close()
	request := fmt.Sprintf("POST %s HTTP/1.1\r\n", pattern) +
		"Host: " + parsed.Host + "\r\n" +
		"Authorization: Bearer " + token + "\r\n" +
		"Content-Type: multipart/form-data; boundary=testboundary\r\n" +
		"Content-Length: 1000\r\n\r\n" +
		"--testboundary\r\nContent-Disposition: form-data; name=\"metadata\"\r\n\r\n{"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("write partial request: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(35 * time.Second)); err != nil {
		t.Fatalf("set client read deadline: %v", err)
	}
	started := time.Now()
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read timeout response: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	if elapsed := time.Since(started); elapsed < 20*time.Second {
		t.Fatalf("idle stall was cut after %s, before the production 30s idle deadline", elapsed)
	}
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408; body = %q", resp.StatusCode, responseBody)
	}
	bodyText := string(responseBody)
	if !strings.Contains(bodyText, "30s read idle deadline") || !strings.Contains(bodyText, "timed out") {
		t.Fatalf("408 body does not accurately describe the idle timeout: %q", bodyText)
	}
	if strings.Contains(bodyText, "Invalid multipart form") {
		t.Fatalf("idle stall was blamed on the multipart form: %q", bodyText)
	}
}

// TestPublishBodyRefreshesWriteDeadlineForLongUpload configures the server with
// a short WriteTimeout and uploads longer than it through the production chain;
// the handler must refresh the response write deadline after parsing so the
// response still arrives instead of the connection closing mid-write.
func TestPublishBodyRefreshesWriteDeadlineForLongUpload(t *testing.T) {
	srv, token := newMountedPublishHarness(t, 300*time.Millisecond)

	body, boundary := shaperPublishBody(t, 128<<10)
	req, err := http.NewRequest(http.MethodPost, srv.URL+schemaRoute.VillagePublishTranscript.Pattern(), &pacedReader{r: body, bitsPerSecond: 1_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Authorization", "Bearer "+token)

	started := time.Now()
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("long upload response was not delivered after the write-deadline refresh: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	if elapsed := time.Since(started); elapsed <= 300*time.Millisecond {
		t.Fatalf("upload finished in %s, expected longer than the 300ms server WriteTimeout", elapsed)
	}
	assertIncompleteTranscriptRefused(t, resp.StatusCode, responseBody)
}

// TestPublishBodyMountedProductionChainOverridesDefaultDeadline proves a
// publish body that outlives the non-publish default read deadline still
// completes because the publish progress middleware installs its own deadline.
func TestPublishBodyMountedProductionChainOverridesDefaultDeadline(t *testing.T) {
	shortDefault := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			next.ServeHTTP(w, r)
		})
	}
	srv, token := newMountedPublishHarness(t, 0, shortDefault)

	body, boundary := shaperPublishBody(t, 64<<10)
	req, err := http.NewRequest(http.MethodPost, srv.URL+schemaRoute.VillagePublishTranscript.Pattern(), &pacedReader{r: body, bitsPerSecond: 1_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Authorization", "Bearer "+token)

	started := time.Now()
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("publish body through the production chain failed: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	if elapsed := time.Since(started); elapsed <= 50*time.Millisecond {
		t.Fatalf("upload finished in %s, expected longer than the 50ms default deadline", elapsed)
	}
	assertIncompleteTranscriptRefused(t, resp.StatusCode, responseBody)
}

// TestPublishBodyIdleStallGets408 holds a connection open after a partial body
// and expects the progress deadline to answer 408, never "Invalid multipart
// form". The idle deadline is scaled so the test stays fast; the code path is
// the production middleware and handler.
func TestPublishBodyIdleStallGets408(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)
	limits := publishBodyLimits{idleTimeout: 250 * time.Millisecond, maxDuration: 5 * time.Second}
	srv := newPublishDeadlineServer(t, limits, h.PublishTranscript)
	pattern := schemaRoute.VillagePublishTranscript.Pattern()

	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	conn, err := net.Dial("tcp", parsed.Host)
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.Close()
	request := fmt.Sprintf("POST %s HTTP/1.1\r\n", pattern) +
		"Host: " + parsed.Host + "\r\n" +
		"Content-Type: multipart/form-data; boundary=testboundary\r\n" +
		"Content-Length: 1000\r\n\r\n" +
		"--testboundary\r\nContent-Disposition: form-data; name=\"metadata\"\r\n\r\n{"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("write partial request: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set client read deadline: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read timeout response: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408; body = %q", resp.StatusCode, responseBody)
	}
	bodyText := string(responseBody)
	if !strings.Contains(bodyText, "read idle deadline") || !strings.Contains(bodyText, "timed out") {
		t.Fatalf("408 body does not accurately describe the timeout: %q", bodyText)
	}
	if strings.Contains(bodyText, "Invalid multipart form") {
		t.Fatalf("idle stall was blamed on the multipart form: %q", bodyText)
	}
}

// TestPublishBodyOverallBudgetGets408 trickles a body slower than the overall
// budget allows while still making progress, so the idle deadline never fires
// and the overall cap must end the request with 408.
func TestPublishBodyOverallBudgetGets408(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)
	limits := publishBodyLimits{idleTimeout: 2 * time.Second, maxDuration: 300 * time.Millisecond}
	srv := newPublishDeadlineServer(t, limits, h.PublishTranscript)

	body, boundary := shaperPublishBody(t, 64<<10)
	req, err := http.NewRequest(http.MethodPost, srv.URL+schemaRoute.VillagePublishTranscript.Pattern(), &pacedReader{r: body, bitsPerSecond: 1_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("request through overall budget failed: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408; body = %q", resp.StatusCode, responseBody)
	}
	bodyText := string(responseBody)
	if !strings.Contains(bodyText, "maximum upload duration") {
		t.Fatalf("408 body does not name the overall budget: %q", bodyText)
	}
}
