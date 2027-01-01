package handler

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	schemaRoute "github.com/peasant-labs/schema/route"
)

//go:embed testdata/publish_body_error_mapping.yaml
var publishBodyErrorMappingYAML []byte

type publishBodyErrorMappingCase struct {
	Name              string   `yaml:"name"`
	Kind              string   `yaml:"kind"`
	Status            int      `yaml:"status"`
	WantErrorContains []string `yaml:"want_error_contains"`
	Why               string   `yaml:"why"`
}

type publishBodyErrorMappingFixture struct {
	RequiredNames []string                      `yaml:"required_names"`
	RequiredKinds map[string]string             `yaml:"required_kinds"`
	Cases         []publishBodyErrorMappingCase `yaml:"cases"`
}

// errorBodyReader returns its configured error on the first read, standing in
// for a connection-level or parser failure without sleeping.
type errorBodyReader struct {
	err error
}

func (r errorBodyReader) Read([]byte) (int, error) { return 0, r.err }

func publishBodyMappingError(testCase publishBodyErrorMappingCase) error {
	switch testCase.Kind {
	case "idle_read_timeout":
		return newPublishReadTimeoutError(true, publishReadIdleTimeout, publishMaxBodyDuration, os.ErrDeadlineExceeded)
	case "overall_read_timeout":
		return newPublishReadTimeoutError(false, publishReadIdleTimeout, publishMaxBodyDuration, os.ErrDeadlineExceeded)
	case "wrapped_network_timeout":
		return fmt.Errorf("multipart: NextPart: %w", &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded})
	case "max_bytes_error":
		return &http.MaxBytesError{Limit: maxPublishRequestBytes}
	case "wrapped_max_bytes_error":
		return fmt.Errorf("multipart: %w", &http.MaxBytesError{Limit: maxPublishRequestBytes})
	case "multipart_message_too_large":
		return multipart.ErrMessageTooLarge
	case "malformed_multipart":
		return errors.New("malformed MIME header: missing colon")
	case "truncated_body":
		return io.ErrUnexpectedEOF
	default:
		return nil
	}
}

// TestPublishTranscriptBodyErrorMapping drives the real PublishTranscript
// handler with body readers that fail in each way the issue distinguishes:
// timeout, MaxBytesError, and genuinely malformed multipart. Status and message
// are pinned by the YAML fixture.
func TestPublishTranscriptBodyErrorMapping(t *testing.T) {
	fixture, err := decodeFixtureDocument[publishBodyErrorMappingFixture](publishBodyErrorMappingYAML)
	if err != nil {
		t.Fatalf("decode the publish body error mapping fixture: %v", err)
	}
	if len(fixture.RequiredNames) == 0 {
		t.Fatal("publish body error mapping fixture has no required-name manifest")
	}
	if len(fixture.RequiredKinds) == 0 {
		t.Fatal("publish body error mapping fixture has no required-kind manifest")
	}
	names := map[string]bool{}
	statusClasses := map[int]bool{}
	publishPath := schemaRoute.VillagePublishTranscript.Pattern()
	for _, testCase := range fixture.Cases {
		if testCase.Name == "" || names[testCase.Name] {
			t.Fatalf("duplicate or empty publish body error mapping case %q", testCase.Name)
		}
		names[testCase.Name] = true
		requiredKind, ok := fixture.RequiredKinds[testCase.Name]
		if !ok {
			t.Fatalf("case %q is not bound to a required kind", testCase.Name)
		}
		if testCase.Kind != requiredKind {
			t.Fatalf("case %q kind = %q, required kind = %q", testCase.Name, testCase.Kind, requiredKind)
		}
		statusClasses[testCase.Status] = true
		if strings.TrimSpace(testCase.Why) == "" {
			t.Fatalf("case %q has no why", testCase.Name)
		}
		bodyErr := publishBodyMappingError(testCase)
		if bodyErr == nil {
			t.Fatalf("case %q has an unhandled kind %q", testCase.Name, testCase.Kind)
		}
		status, message := classifyPublishBodyError(bodyErr)
		if status != testCase.Status {
			t.Fatalf("case %q classified status = %d, want %d; message = %q", testCase.Name, status, testCase.Status, message)
		}
		for _, want := range testCase.WantErrorContains {
			if !strings.Contains(message, want) {
				t.Fatalf("case %q classified message %q missing %q", testCase.Name, message, want)
			}
		}
		if testCase.Kind == "overall_read_timeout" && !strings.Contains(message, "minimum supported rate of "+publishMinSupportedRateLabel()) {
			t.Fatalf("case %q classified message %q does not use the rate constant label %q", testCase.Name, message, publishMinSupportedRateLabel())
		}

		t.Run(testCase.Name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, publishPath, errorBodyReader{err: bodyErr})
			r.Header.Set("Content-Type", "multipart/form-data; boundary=testboundary")
			r = r.WithContext(withTestUser(r.Context()))
			w := httptest.NewRecorder()

			newTestHandler(&mockQuerier{}, nil).PublishTranscript(w, r)

			if w.Code != testCase.Status {
				t.Fatalf("status = %d, want %d; body = %q", w.Code, testCase.Status, w.Body.String())
			}
			body := w.Body.String()
			for _, want := range testCase.WantErrorContains {
				if !strings.Contains(body, want) {
					t.Fatalf("body %q missing %q", body, want)
				}
			}
			if testCase.Status != http.StatusBadRequest && strings.Contains(body, "Invalid multipart form") {
				t.Fatalf("case %q blamed the multipart form: %q", testCase.Name, body)
			}
		})
	}
	for _, required := range fixture.RequiredNames {
		if !names[required] {
			t.Fatalf("required-name manifest names a missing case %q", required)
		}
		if _, ok := fixture.RequiredKinds[required]; !ok {
			t.Fatalf("required-name manifest case %q is not bound to a kind", required)
		}
	}
	if len(names) != len(fixture.RequiredNames) {
		t.Fatalf("required-name manifest covers %d of %d cases; every case must be named", len(fixture.RequiredNames), len(names))
	}
	if len(fixture.RequiredKinds) != len(fixture.RequiredNames) {
		t.Fatalf("required-kind manifest covers %d of %d required names", len(fixture.RequiredKinds), len(fixture.RequiredNames))
	}
	for _, status := range []int{http.StatusBadRequest, http.StatusRequestTimeout, http.StatusRequestEntityTooLarge} {
		if !statusClasses[status] {
			t.Fatalf("publish body error mapping fixture has no case for status %d", status)
		}
	}
}

// TestPublishReadBudget pins the overall cap derived from the request size and
// the documented minimum supported upload rate.
func TestPublishReadBudget(t *testing.T) {
	if publishMinSupportedBitsPerSecond != 1_000_000 {
		t.Fatalf("minimum supported rate = %d bits/s, want 1 Mbit/s", publishMinSupportedBitsPerSecond)
	}
	if label := publishMinSupportedRateLabel(); label != "1 Mbit/s" {
		t.Fatalf("minimum supported rate label = %q, want 1 Mbit/s", label)
	}
	if PublishResponseWriteTimeout != 30*time.Second {
		t.Fatalf("PublishResponseWriteTimeout = %s, want 30s", PublishResponseWriteTimeout)
	}
	if publishMaxBodyDuration != publishReadBudget(maxPublishRequestBytes) {
		t.Fatalf("publishMaxBodyDuration = %s, want the budget derived from maxPublishRequestBytes", publishMaxBodyDuration)
	}
	// 256 MiB at 1 Mbit/s: ceil(268435456*8 / 1_000_000) = 2148 seconds.
	if publishMaxBodyDuration.String() != "35m48s" {
		t.Fatalf("publishMaxBodyDuration = %s, want 35m48s", publishMaxBodyDuration)
	}
}
