//go:build integration

package handler

import (
	"bufio"
	"bytes"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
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
// a transcript file padded to transcriptBytes.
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

func newPublishDeadlineServer(t *testing.T, limits publishBodyLimits, next http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/api/v1/transcripts/publish", publishBodyReadDeadlineWith(limits)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(withTestUser(r.Context()))
		next.ServeHTTP(w, r)
	})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestPublishBodySurvivesTenMbitShaper sends a body whose transfer exceeds the
// former 15 s global ReadTimeout at 10 Mbit/s. It must reach content validation
// instead of being cut off mid-body.
func TestPublishBodySurvivesTenMbitShaper(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)
	srv := newPublishDeadlineServer(t, defaultPublishBodyLimits, h.PublishTranscript)

	body, boundary := shaperPublishBody(t, 20<<20)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/transcripts/publish", &pacedReader{r: body, bitsPerSecond: 10_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)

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
	if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusRequestEntityTooLarge {
		t.Fatalf("20 MiB through a 10 Mbit shaper was cut off: status=%d body=%q", resp.StatusCode, responseBody)
	}
	if strings.Contains(string(responseBody), "Invalid multipart form") || strings.Contains(string(responseBody), "timed out") {
		t.Fatalf("20 MiB body did not finish parsing: status=%d body=%q", resp.StatusCode, responseBody)
	}
}

// TestPublishBodySurvivesOneMbitShaper sends a body slowly at the documented
// minimum supported rate; steady progress must keep the per-read deadline alive.
func TestPublishBodySurvivesOneMbitShaper(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)
	srv := newPublishDeadlineServer(t, defaultPublishBodyLimits, h.PublishTranscript)

	body, boundary := shaperPublishBody(t, 384<<10)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/transcripts/publish", &pacedReader{r: body, bitsPerSecond: 1_000_000})
	if err != nil {
		t.Fatalf("build publish request: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("publish through 1 Mbit shaper failed: %v", err)
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusRequestEntityTooLarge {
		t.Fatalf("384 KiB through a 1 Mbit shaper was cut off: status=%d body=%q", resp.StatusCode, responseBody)
	}
	if strings.Contains(string(responseBody), "Invalid multipart form") || strings.Contains(string(responseBody), "timed out") {
		t.Fatalf("384 KiB body did not finish parsing: status=%d body=%q", resp.StatusCode, responseBody)
	}
}

// TestPublishBodyIdleStallGets408 holds a connection open after a partial body
// and expects the progress deadline to answer 408, never "Invalid multipart
// form". The idle deadline is scaled so the test stays fast; the code path is
// the production middleware and handler.
func TestPublishBodyIdleStallGets408(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)
	limits := publishBodyLimits{idleTimeout: 250 * time.Millisecond, maxDuration: 5 * time.Second, writeTimeout: time.Second}
	srv := newPublishDeadlineServer(t, limits, h.PublishTranscript)

	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	conn, err := net.Dial("tcp", parsed.Host)
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.Close()
	request := "POST /api/v1/transcripts/publish HTTP/1.1\r\n" +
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
	limits := publishBodyLimits{idleTimeout: 2 * time.Second, maxDuration: 300 * time.Millisecond, writeTimeout: time.Second}
	srv := newPublishDeadlineServer(t, limits, h.PublishTranscript)

	body, boundary := shaperPublishBody(t, 64<<10)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/transcripts/publish", &pacedReader{r: body, bitsPerSecond: 1_000_000})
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
