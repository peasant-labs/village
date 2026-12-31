package handler

import (
	_ "embed"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/large_transcript_unread_parts.yaml
var largeTranscriptUnreadPartsYAML []byte

// brokenRead is the read of an upload that fails.
type brokenRead string

const (
	brokenReadNone    brokenRead = ""
	brokenReadSeek    brokenRead = "seek"
	brokenReadContent brokenRead = "read"
)

// brokenUpload fails one read of an upload. The content is whole before the
// read fails, so an answer taken from it would show.
type brokenUpload struct {
	*strings.Reader
	fails brokenRead
}

var errBrokenUpload = errors.New("the disk failed")

func (u brokenUpload) Seek(offset int64, whence int) (int64, error) {
	if u.fails == brokenReadSeek {
		return 0, errBrokenUpload
	}
	return u.Reader.Seek(offset, whence)
}

func (u brokenUpload) Read(p []byte) (int, error) {
	n, err := u.Reader.Read(p)
	if u.fails == brokenReadContent && errors.Is(err, io.EOF) {
		err = errBrokenUpload
	}
	return n, err
}

func TestLargeTranscriptUnreadParts(t *testing.T) {
	fixture, err := decodeFixtureDocument[struct {
		RequiredNames []string `yaml:"required_names"`
		Cases         []struct {
			Name        string     `yaml:"name"`
			Content     string     `yaml:"content"`
			Unit        string     `yaml:"unit"`
			Repeat      int        `yaml:"repeat"`
			Fails       brokenRead `yaml:"fails"`
			UnreadParts bool       `yaml:"unread_parts"`
		} `yaml:"cases"`
	}](largeTranscriptUnreadPartsYAML)
	if err != nil {
		t.Fatalf("decode the large transcript fixture: %v", err)
	}
	var names []string
	for _, c := range fixture.Cases {
		names = append(names, c.Name)
		t.Run(c.Name, func(t *testing.T) {
			if !slices.Contains([]brokenRead{brokenReadNone, brokenReadSeek, brokenReadContent}, c.Fails) {
				t.Fatalf("unknown failing read %q", c.Fails)
			}
			content := strings.Replace(c.Content, "@repeat@", strings.Repeat(c.Unit, c.Repeat), 1)
			var got bool
			allocations := testing.AllocsPerRun(5, func() {
				got = largeTranscriptCarriesUnreadParts(brokenUpload{Reader: strings.NewReader(content), fails: c.Fails})
			})
			if got != c.UnreadParts {
				t.Fatalf("unread parts = %t, want %t", got, c.UnreadParts)
			}
			// The scan runs on hundreds of MB, so it may not allocate per key.
			if allocations > 50 {
				t.Fatalf("the scan made %.0f allocations", allocations)
			}
		})
	}
	if len(names) == 0 || !slices.Equal(names, fixture.RequiredNames) {
		t.Fatalf("cases %v do not match required_names %v", names, fixture.RequiredNames)
	}
}
