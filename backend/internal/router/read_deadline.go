package router

import (
	"net/http"
	"time"
)

const (
	// ReadHeaderTimeout bounds reading request headers on every route.
	ReadHeaderTimeout = 15 * time.Second
	// requestReadTimeout preserves the former server-wide read protection on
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
			_ = rc.SetReadDeadline(time.Now().Add(timeout))
			next.ServeHTTP(w, r)
		})
	}
}
