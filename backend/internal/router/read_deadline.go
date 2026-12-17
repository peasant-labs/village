package router

import (
	"errors"
	"log"
	"net/http"
	"time"
)

const (
	// ReadHeaderTimeout bounds reading request headers on every route.
	// It runs before the request handler, and requestReadTimeout starts once
	// the handler is entered, so a slow-header plus slow-body client gets at
	// most about 30s on non-publish routes rather than the former single 15s
	// ReadTimeout; this phase split is intentional to keep publish bodies
	// unbounded by one whole-request cap.
	ReadHeaderTimeout = 15 * time.Second
	// requestReadTimeout preserves read protection on the request body for
	// routes that do not opt into a per-read progress deadline. Publish and
	// batch replace this deadline with their own progress deadline.
	requestReadTimeout = 15 * time.Second
)

func defaultRequestReadDeadline(next http.Handler) http.Handler {
	return requestReadDeadline(requestReadTimeout)(next)
}

func requestReadDeadline(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rc := http.NewResponseController(w)
			// The server resets the connection's read deadline before the next
			// request, so the deadline is intentionally left in place here.
			if err := rc.SetReadDeadline(time.Now().Add(timeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				log.Printf("request read deadline update failed: %v", err)
			}
			next.ServeHTTP(w, r)
		})
	}
}
