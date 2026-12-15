package handler

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

const (
	// publishReadIdleTimeout bounds how long a publish or batch body read may
	// make no progress before the server ends the request with 408. A client
	// that keeps delivering bytes extends the deadline on every successful read.
	publishReadIdleTimeout = 30 * time.Second
	// publishMinSupportedBitsPerSecond is the slowest upload rate Village
	// documents as supported for a publish body. Together with
	// maxPublishRequestBytes it derives the overall read budget below, so a
	// client trickling bytes slowly cannot hold a connection open forever.
	publishMinSupportedBitsPerSecond = 1_000_000
	// publishResponseWriteTimeout matches the server's WriteTimeout. The write
	// window is refreshed once the body has been read so a long upload does not
	// consume the time available to write the response.
	publishResponseWriteTimeout = 30 * time.Second
)

// publishMaxBodyDuration is the overall cap on reading a publish or batch body
// at the minimum supported rate: ceil(maxPublishRequestBytes * 8 / 1 Mbit/s).
var publishMaxBodyDuration = publishReadBudget(maxPublishRequestBytes)

func publishReadBudget(maxBytes int64) time.Duration {
	seconds := (maxBytes*8 + publishMinSupportedBitsPerSecond - 1) / publishMinSupportedBitsPerSecond
	return time.Duration(seconds) * time.Second
}

type publishBodyLimits struct {
	idleTimeout  time.Duration
	maxDuration  time.Duration
	writeTimeout time.Duration
}

var defaultPublishBodyLimits = publishBodyLimits{
	idleTimeout:  publishReadIdleTimeout,
	maxDuration:  publishMaxBodyDuration,
	writeTimeout: publishResponseWriteTimeout,
}

// publishBodyReadDeadline gives the publish and batch routes a progress read
// deadline instead of the whole-request deadline applied to other routes: each
// successful body read pushes the idle deadline forward, while the total body
// budget stays bounded by publishMaxBodyDuration.
func publishBodyReadDeadline(next http.Handler) http.Handler {
	return publishBodyReadDeadlineWith(defaultPublishBodyLimits)(next)
}

func publishBodyReadDeadlineWith(limits publishBodyLimits) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body == nil || r.Body == http.NoBody {
				next.ServeHTTP(w, r)
				return
			}
			rc := http.NewResponseController(w)
			r.Body = &publishProgressBody{
				body:        r.Body,
				rc:          rc,
				idle:        limits.idleTimeout,
				maxDuration: limits.maxDuration,
				deadline:    time.Now().Add(limits.maxDuration),
			}
			// The server resets the connection's read deadline before the next
			// request, so the deadline is intentionally left in place here.
			next.ServeHTTP(w, r)
		})
	}
}

type publishProgressBody struct {
	body        io.ReadCloser
	rc          *http.ResponseController
	idle        time.Duration
	maxDuration time.Duration
	deadline    time.Time
}

func (p *publishProgressBody) Read(dst []byte) (int, error) {
	p.extendDeadline(time.Now())
	n, err := p.body.Read(dst)
	if n > 0 {
		p.extendDeadline(time.Now())
	}
	if err != nil {
		if isPublishReadTimeout(err) {
			overall := !time.Now().Before(p.deadline)
			return n, newPublishReadTimeoutError(!overall, p.idle, p.maxDuration, err)
		}
		return n, err
	}
	return n, nil
}

func (p *publishProgressBody) extendDeadline(now time.Time) {
	deadline := now.Add(p.idle)
	if p.deadline.Before(deadline) {
		deadline = p.deadline
	}
	_ = p.rc.SetReadDeadline(deadline)
}

func (p *publishProgressBody) Close() error { return p.body.Close() }

type publishBodyTimeoutError struct {
	idle        bool
	idleTimeout time.Duration
	maxDuration time.Duration
	err         error
}

func newPublishReadTimeoutError(idle bool, idleTimeout, maxDuration time.Duration, cause error) *publishBodyTimeoutError {
	return &publishBodyTimeoutError{idle: idle, idleTimeout: idleTimeout, maxDuration: maxDuration, err: cause}
}

func (e *publishBodyTimeoutError) Error() string {
	if e.idle {
		return fmt.Sprintf("Publish request timed out: the request body stalled past the %s read idle deadline; no transcript was written; retry from a stable connection", e.idleTimeout)
	}
	return fmt.Sprintf("Publish request timed out: the request body exceeded the %s maximum upload duration at the minimum supported rate of 1 Mbit/s; no transcript was written; retry from a faster connection", e.maxDuration)
}

func (e *publishBodyTimeoutError) Unwrap() error { return e.err }
func (e *publishBodyTimeoutError) Timeout() bool { return true }

func isPublishReadTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// classifyPublishBodyError maps a PublishTranscript body/parse failure to its
// HTTP status and message: 413 for an oversized body, 408 for a read timeout,
// and 400 only for a genuinely malformed multipart body.
func classifyPublishBodyError(err error) (int, string) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("Request body too large: the publish request exceeds the %d-byte limit", maxPublishRequestBytes)
	}
	var timeoutErr *publishBodyTimeoutError
	if errors.As(err, &timeoutErr) {
		return http.StatusRequestTimeout, timeoutErr.Error()
	}
	if isPublishReadTimeout(err) {
		return http.StatusRequestTimeout, "Publish request timed out while reading the request body; no transcript was written; retry the request"
	}
	return http.StatusBadRequest, "Invalid multipart form"
}

// refreshPublishResponseWriteDeadline gives the response a fresh write window
// after a long request body has been read.
func refreshPublishResponseWriteDeadline(w http.ResponseWriter, timeout time.Duration) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(timeout))
}
