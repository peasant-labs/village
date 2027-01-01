package router

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/middleware"
)

// TestDefaultRequestReadDeadlineCutsStalledBody proves non-publish routes keep
// their whole-request read protection through the production logger and
// default deadline middleware on a chi router. The production timeout is 15s;
// the middleware is exercised at a scaled timeout over a real connection so the
// same deadline path is observed quickly.
func TestDefaultRequestReadDeadlineCutsStalledBody(t *testing.T) {
	pattern := schemaRoute.VillagePushAnnotations.Pattern()
	routes := chi.NewRouter()
	routes.Use(middleware.RequestLogger(log.New(io.Discard, "", 0)))
	routes.Use(requestReadDeadline(200 * time.Millisecond))
	routes.Post(pattern, func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(routes)
	defer srv.Close()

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
		"Content-Length: 1000\r\n\r\npartial"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("write partial request: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set client read deadline: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408", resp.StatusCode)
	}
}

func TestReadHeaderTimeoutValue(t *testing.T) {
	if ReadHeaderTimeout != 15*time.Second {
		t.Fatalf("ReadHeaderTimeout = %s, want 15s", ReadHeaderTimeout)
	}
	if requestReadTimeout != 15*time.Second {
		t.Fatalf("requestReadTimeout = %s, want 15s", requestReadTimeout)
	}
}
