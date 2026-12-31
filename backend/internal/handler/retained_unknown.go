package handler

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"
)

//go:embed testdata/retained_unknown.yaml
var retainedUnknownYAML []byte

var retainedUnknownCaseNames = [...]string{
	"claude_unknown_records_and_blocks",
	"codex_unknown_records_and_blocks",
	"cursor_unknown_records_and_blocks",
	"strike_unknown_records_and_blocks",
	"opencode_unknown_records_and_blocks",
	"pi_large_unknown_records_and_blocks",
}

type retainedUnknownCase struct {
	Name    string         `yaml:"name"`
	Harness schema.Harness `yaml:"harness"`
	Padding int            `yaml:"padding"`
	Content string         `yaml:"-"`
}

func loadRetainedUnknownFixtures(raw []byte) ([]retainedUnknownCase, error) {
	var corpus struct {
		Content string                `yaml:"content"`
		Cases   []retainedUnknownCase `yaml:"cases"`
	}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	if err := d.Decode(&corpus); err != nil {
		return nil, err
	}
	var trailing any
	if err := d.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("retained evidence fixture must contain exactly one YAML document")
	}
	seen := map[string]bool{}
	harnesses := map[schema.Harness]bool{}
	for i := range corpus.Cases {
		c := &corpus.Cases[i]
		if !slices.Contains(retainedUnknownCaseNames[:], c.Name) || seen[c.Name] || c.Padding < 1 || c.Padding > 8<<20 || c.Harness == "" {
			return nil, fmt.Errorf("invalid retained evidence fixture %q; restore the named corpus and bounded payload size", c.Name)
		}
		seen[c.Name] = true
		if harnesses[c.Harness] {
			return nil, fmt.Errorf("duplicate retained evidence fixture harness %q", c.Harness)
		}
		harnesses[c.Harness] = true
		c.Content = strings.ReplaceAll(strings.ReplaceAll(corpus.Content, "HARNESS", string(c.Harness)), "PADDING", strings.Repeat("x", c.Padding))
	}
	for _, name := range retainedUnknownCaseNames {
		if !seen[name] {
			return nil, fmt.Errorf("retained evidence fixture %q is missing; restore the preservation corpus", name)
		}
	}
	for _, harness := range []schema.Harness{schema.HarnessClaudeCode, schema.HarnessCodex, schema.HarnessCursor, schema.HarnessStrike, schema.HarnessOpenCode, schema.HarnessPi} {
		if !harnesses[harness] {
			return nil, fmt.Errorf("retained evidence corpus omits harness %q", harness)
		}
		delete(harnesses, harness)
	}
	if len(harnesses) != 0 {
		return nil, fmt.Errorf("retained evidence corpus contains unexpected harnesses")
	}
	return corpus.Cases, nil
}

// Run the same typed migration and canonical rewrite used by content reads.
// Comparing the entire payload also pins lexical JSON text, ordering and known
// siblings. Failure withholds the base advertisement and refuses enriched writes.
func proveRetainedUnknownPreservation(encoder contentRewriteEncoder) error {
	cases, err := loadRetainedUnknownFixtures(retainedUnknownYAML)
	if err != nil {
		return err
	}
	for _, c := range cases {
		original, err := schema.DecodeTranscriptContentRaw([]byte(c.Content))
		if err != nil {
			return err
		}
		required := []schema.ContentCapability{schema.ContentCapabilityRetainedUnknownV1}
		if !slices.Equal(schema.RequiredContentCapabilities(*original.SessionDetail), required) {
			return fmt.Errorf("retained evidence fixture %q has unexpected capability membership", c.Name)
		}
		migrated, _, err := NewContentMigrator().Migrate(context.Background(), []byte(c.Content))
		if err != nil {
			return err
		}
		encoded, err := encoder.Encode(currentContractVersion, migrated)
		if err != nil {
			return err
		}
		got, _, err := NewContentMigrator().Migrate(context.Background(), encoded)
		if err != nil {
			return err
		}
		original.SessionDetail.SchemaVersion = got.SchemaVersion
		if !equalPublicPayloads(original.SessionDetail, got) {
			return fmt.Errorf("retained unknown preservation failed for %q in canonical migration/rewrite; capabilities are withheld because evidence or partial signaling changed; restore lossless encoding and restart", c.Name)
		}
	}
	return nil
}

// retainedUnknownMember is the wire name of the list of retained unread parts.
const retainedUnknownMember = "retainedUnknown"

// maxRetainedUnknownKeyBytes bounds the keys worth unescaping: the member name
// with every character written as a six-byte \u escape, plus the quotes.
const maxRetainedUnknownKeyBytes = len(retainedUnknownMember)*6 + 2

// carriesRetainedUnknown reports whether raw holds at least one retained unread
// part. It counts a non-empty retainedUnknown member at any depth and under any
// spelling encoding/json would match, whatever diagnostics says, so neither an
// omitted flag nor an unpublished place hides a part. The name inside
// conversation text is not a member and does not count.
//
// raw must already have passed JSON validation. The scan reads the bytes in
// place and keeps nothing, because it runs on bodies up to
// contentWireLimitBytes that the caller already holds decoded.
func carriesRetainedUnknown(raw []byte) bool {
	for i := 0; i < len(raw); {
		if raw[i] != '"' {
			i++
			continue
		}
		start := i
		for i++; raw[i] != '"'; i++ {
			if raw[i] == '\\' {
				i++
			}
		}
		i++
		// Only a member name is followed by a colon.
		value, isKey := bytes.CutPrefix(bytes.TrimLeft(raw[i:], jsonWhitespace), []byte(":"))
		if isKey && isRetainedUnknownKey(raw[start:i]) && !emptyRetainedUnknown(value) {
			return true
		}
	}
	return false
}

// largeTranscriptCarriesUnreadParts answers carriesRetainedUnknown for an upload
// over the general limit, which is refused whatever this says. It only chooses
// the words, so a file that cannot be read again gets the general ones.
func largeTranscriptCarriesUnreadParts(file io.ReadSeeker) bool {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return false
	}
	found, err := streamCarriesRetainedUnknown(file)
	return err == nil && found
}

// streamCarriesRetainedUnknown answers carriesRetainedUnknown for a document too
// large to hold. It keeps one buffer and never fails on malformed JSON. Only one
// JSON object can have the limit for unread parts, so raw JSONL and text answer
// false whatever their members are named.
func streamCarriesRetainedUnknown(r io.Reader) (bool, error) {
	in := bufio.NewReaderSize(r, 64<<10)
	key := make([]byte, 0, maxRetainedUnknownKeyBytes+1)
	next := func() (byte, error) {
		for {
			c, err := in.ReadByte()
			if err != nil || strings.IndexByte(jsonWhitespace, c) < 0 {
				return c, err
			}
		}
	}
	found, depth := false, 0
	err := func() error {
		c, err := next()
		if err != nil || c != '{' {
			return err
		}
		for depth = 1; depth > 0; {
			if c, err = in.ReadByte(); err != nil {
				return err
			}
			switch c {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
			if c != '"' {
				continue
			}
			// A longer string cannot be the name, so its rest is not kept.
			key = append(key[:0], c)
			for escaped := false; ; {
				if c, err = in.ReadByte(); err != nil {
					return err
				}
				if len(key) <= maxRetainedUnknownKeyBytes {
					key = append(key, c)
				}
				if c == '"' && !escaped {
					break
				}
				escaped = c == '\\' && !escaped
			}
			if c, err = next(); err != nil {
				return err
			}
			if !found && c == ':' && isRetainedUnknownKey(key) {
				if c, err = next(); err != nil {
					return err
				}
				if c == '[' {
					depth++
					if c, err = next(); err != nil {
						return err
					}
					found = c != ']'
				} else {
					found = c != 'n'
				}
			}
			// The byte may open the next string or close an object.
			if err := in.UnreadByte(); err != nil {
				return err
			}
		}
		// Anything after the object makes this JSONL.
		if _, err = next(); err == nil {
			found = false
		}
		return err
	}()
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return found, nil
}

const jsonWhitespace = " \t\r\n"

func isRetainedUnknownKey(quoted []byte) bool {
	// Every spelling of the name is at least as long as the name. This comes first:
	// unescaping costs an allocation, and a document can hold millions of keys.
	if len(quoted) < len(retainedUnknownMember)+2 || len(quoted) > maxRetainedUnknownKeyBytes {
		return false
	}
	if bytes.IndexByte(quoted, '\\') < 0 {
		return bytes.EqualFold(quoted[1:len(quoted)-1], []byte(retainedUnknownMember))
	}
	var key string
	return json.Unmarshal(quoted, &key) == nil && strings.EqualFold(key, retainedUnknownMember)
}

// emptyRetainedUnknown reports whether the member value at the start of rest is
// null or an empty list.
func emptyRetainedUnknown(rest []byte) bool {
	rest = bytes.TrimLeft(rest, jsonWhitespace)
	if bytes.HasPrefix(rest, []byte("null")) {
		return true
	}
	list, ok := bytes.CutPrefix(rest, []byte("["))
	return ok && bytes.HasPrefix(bytes.TrimLeft(list, jsonWhitespace), []byte("]"))
}

// Payload is already validated JSON TEXT, not an object to normalize. Decode
// only for scanning: escaped Unicode and nested JSON strings must not hide a
// secret. UseNumber accepts arbitrary lexical numbers without float conversion.
// The original payload is never replaced by this inspection representation.
func (h *Handler) scanRetainedUnknown(detail *schema.SessionDetailPayload) ([]string, error) {
	if detail == nil {
		return nil, nil
	}
	var issues []string
	// Limits bound inspection, not retention. Exhaustion is a refusal before
	// storage, never permission to accept an incompletely scanned payload.
	remainingBytes, remainingNodes := 64<<20, 1<<20
	inspectionError := func() error {
		return fmt.Errorf("Redaction check failed. Retained payload inspection could not complete safely in handler.scanRetainedUnknown before storage; no content was written; simplify embedded JSON or redact it at the source and retry")
	}
	var visit func(any, int) error
	var inspect func(string, int) error
	inspect = func(text string, layers int) error {
		remainingBytes -= len(text)
		if remainingBytes < 0 {
			return inspectionError()
		}
		if !json.Valid([]byte(text)) {
			if layers == 0 {
				return inspectionError()
			}
			return nil
		}
		if layers > 16 {
			return inspectionError()
		}
		if err := schema.ScanRawJSONDocument([]byte(text), schema.RawJSONPathPolicy{MaxDocumentBytes: 8 << 20, MaxDocumentDepth: 64}); err != nil {
			return inspectionError()
		}
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return inspectionError()
		}
		return visit(value, layers)
	}
	visit = func(value any, layers int) error {
		remainingNodes--
		if remainingNodes < 0 {
			return inspectionError()
		}
		switch v := value.(type) {
		case string:
			issues = append(issues, h.scanTranscriptContent([]byte(v))...)
			return inspect(v, layers+1)
		case []any:
			for _, child := range v {
				if err := visit(child, layers); err != nil {
					return err
				}
			}
		case map[string]any:
			for key, child := range v {
				if err := visit(key, layers); err != nil {
					return err
				}
				// Key/value patterns such as api_key must not be hidden by JSON quotes.
				if text, ok := child.(string); ok {
					issues = append(issues, h.scanTranscriptContent([]byte(key+"="+text))...)
				}
				if err := visit(child, layers); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, record := range detail.RetainedUnknown {
		issues = append(issues, h.scanTranscriptContent([]byte(record.Payload))...)
		if err := inspect(record.Payload, 0); err != nil {
			return nil, err
		}
	}
	return issues, nil
}
