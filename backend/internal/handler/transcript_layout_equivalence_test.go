package handler

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/peasant-labs/schema"
)

//go:embed testdata/layout_scan_equivalence.yaml
var layoutScanEquivalenceYAML []byte

type layoutScanEquivalenceCase struct {
	Name           string `yaml:"name"`
	Why            string `yaml:"why"`
	Document       string `yaml:"document"`
	DocumentBase64 string `yaml:"document_base64"`
}

var requiredLayoutScanEquivalenceCases = []string{
	"plain-turns",
	"usage-present",
	"usage-null",
	"usage-absent",
	"tool-calls-with-usage",
	"tool-calls-without-usage",
	"tool-calls-wrong-type",
	"content-parts-omitted-image",
	"content-parts-image-without-reason",
	"content-parts-wrong-typed-parts",
	"content-parts-non-array",
	"wrong-typed-turn-element",
	"case-variant-keys",
	"case-variant-exact-preference",
	"duplicate-keys-last-wins",
	"escaped-key-names",
	"strings-with-delimiters-and-escapes",
	"deep-nesting",
	"invalid-utf8-in-string",
	"syntax-error-trailing-comma",
	"syntax-error-unclosed-turn",
	"empty-array",
	"null-turns-and-null-elements",
	"history-sections",
	"duplicate-image-merges-into-existing-struct",
	"duplicate-image-null-clears-pointer",
	"duplicate-image-empty-reason-overwrites",
	"duplicate-omitted-reason-null-is-noop",
	"duplicate-part-type-null-is-noop",
	"duplicate-tool-calls-last-wins",
	"duplicate-tool-call-usage-last-wins",
	"duplicate-content-parts-last-wins",
	"envelope-missing-session-detail",
	"envelope-duplicate-session-detail",
	"envelope-trailing-content",
	"envelope-non-object-root",
	"envelope-native-metadata-spans",
	"envelope-non-array-earlier-history",
	"truncation-mid-string",
	"truncation-mid-escape",
	"truncation-mid-literal",
	"trailing-fraction-after-turn-array",
	"trailing-exponent-after-turn-array",
	"trailing-fraction-after-history-turn-array",
	"trailing-literal-after-turn-array",
	"trailing-string-after-turn-array",
	"escaped-fact-string-values",
	"content-parts-non-string-type",
}

func loadLayoutScanEquivalenceCases(t testing.TB) []layoutScanEquivalenceCase {
	t.Helper()
	cases, err := decodeFixtureRows[layoutScanEquivalenceCase](layoutScanEquivalenceYAML)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(cases))
	for _, c := range cases {
		if c.Name == "" || c.Why == "" || seen[c.Name] {
			t.Fatalf("layout scan equivalence case must have a unique name and reason: %q", c.Name)
		}
		if (c.Document == "") == (c.DocumentBase64 == "") {
			t.Fatalf("layout scan equivalence case %q must set exactly one of document or document_base64", c.Name)
		}
		seen[c.Name] = true
	}
	required := make(map[string]bool, len(requiredLayoutScanEquivalenceCases))
	for _, name := range requiredLayoutScanEquivalenceCases {
		if !seen[name] {
			t.Fatalf("layout scan equivalence fixture missing required case %q", name)
		}
		required[name] = true
	}
	for name := range seen {
		if !required[name] {
			t.Fatalf("layout scan equivalence fixture has unlisted case %q", name)
		}
	}
	return cases
}

func (c layoutScanEquivalenceCase) bytes(t testing.TB) []byte {
	t.Helper()
	if c.DocumentBase64 != "" {
		b, err := base64.StdEncoding.DecodeString(c.DocumentBase64)
		if err != nil {
			t.Fatalf("decode document_base64 for %q: %v", c.Name, err)
		}
		return b
	}
	return []byte(c.Document)
}

// oracleLayoutScanner is the reference decoder-based layout scanner kept as a
// differential test oracle for scanContentLayout.
type oracleLayoutScanner struct {
	dec           *json.Decoder
	omittedImages int
}

func scanContentLayoutOracle(document []byte) (contentLayout, error) {
	scanner := oracleLayoutScanner{dec: json.NewDecoder(bytes.NewReader(document))}
	layout, err := scanner.envelope()
	if err != nil {
		return contentLayout{}, fmt.Errorf("the stored document has no indexable structure in handler.scanContentLayout: %w; nothing was indexed; republish the transcript", err)
	}
	if _, err := scanner.dec.Token(); !errors.Is(err, io.EOF) {
		return contentLayout{}, errors.New("the stored document has content after its envelope in handler.scanContentLayout; nothing was indexed; republish the transcript")
	}
	layout.OmittedImages = scanner.omittedImages
	return layout, nil
}

func (s *oracleLayoutScanner) envelope() (contentLayout, error) {
	var layout contentLayout
	seenDetail := false
	err := s.members(func(key string) error {
		if key != "sessionDetail" {
			_, err := s.skip()
			return err
		}
		if seenDetail {
			return errors.New("sessionDetail appears twice")
		}
		seenDetail = true
		span, err := s.detail(&layout)
		layout.Detail = span
		return err
	})
	if err != nil {
		return contentLayout{}, err
	}
	if !seenDetail {
		return contentLayout{}, errors.New("sessionDetail is absent")
	}
	return layout, nil
}

func (s *oracleLayoutScanner) detail(layout *contentLayout) (byteSpan, error) {
	seen := map[string]bool{}
	return s.object(func(key string) error {
		switch key {
		case detailHarnessKey, "turns", "earlierHistory", "nativeMetadata":
			if seen[key] {
				return fmt.Errorf("%s appears twice", key)
			}
			seen[key] = true
		default:
			_, err := s.skip()
			return err
		}
		switch key {
		case detailHarnessKey:
			raw, err := s.skip()
			if err != nil {
				return err
			}
			var harness *string
			if err := json.Unmarshal(raw.bytes, &harness); err != nil {
				return errors.New("harness is not a string")
			}
			if harness != nil {
				layout.Harness = *harness
			}
		case "turns":
			partition, err := s.turnArray()
			partition.Native = layout.Main.Native
			layout.Main = partition
			return err
		case "nativeMetadata":
			value, err := s.skip()
			if err != nil {
				return err
			}
			layout.Main.Native = value.span
		case "earlierHistory":
			return s.history(layout)
		}
		return nil
	})
}

func (s *oracleLayoutScanner) history(layout *contentLayout) error {
	token, err := s.dec.Token()
	if err != nil {
		return fmt.Errorf("earlierHistory: %w", err)
	}
	if token == nil {
		return nil
	}
	if token != json.Delim('[') {
		return errors.New("earlierHistory is not an array")
	}
	for s.dec.More() {
		partition := partitionLayout{UsagePresent: schema.TranscriptUsageUnknown}
		seen := false
		if _, err := s.object(func(key string) error {
			if key == "state" {
				value, err := s.skip()
				if err == nil {
					_ = json.Unmarshal(value.bytes, &partition.State)
				}
				return err
			}
			if key == "nativeMetadata" {
				value, err := s.skip()
				if err == nil {
					partition.Native = value.span
				}
				return err
			}
			if key != "turns" {
				_, err := s.skip()
				return err
			}
			if seen {
				return errors.New("a history section has two turn arrays")
			}
			seen = true
			var err error
			prior := partition
			partition, err = s.turnArray()
			partition.State, partition.Native = prior.State, prior.Native
			return err
		}); err != nil {
			return fmt.Errorf("earlierHistory[%d]: %w", len(layout.History), err)
		}
		layout.History = append(layout.History, partition)
	}
	return s.close(']')
}

func (s *oracleLayoutScanner) turnArray() (partitionLayout, error) {
	token, err := s.dec.Token()
	if err != nil {
		return partitionLayout{}, err
	}
	if token == nil {
		return partitionLayout{UsagePresent: schema.TranscriptUsageUnknown}, nil
	}
	if token != json.Delim('[') {
		return partitionLayout{}, errors.New("turns is not an array")
	}
	start := s.dec.InputOffset() - 1
	usage := schema.TranscriptUsageUnknown
	stored := 0
	for s.dec.More() {
		var row storedTurnFacts
		err := s.dec.Decode(&row)
		stored++
		if err != nil {
			var mismatch *json.UnmarshalTypeError
			if errors.As(err, &mismatch) {
				continue
			}
			return partitionLayout{}, err
		}
		if len(row.Usage) > 0 && string(row.Usage) != "null" {
			usage = schema.TranscriptUsagePresent
		}
		var tools []struct {
			Usage json.RawMessage `json:"usage"`
		}
		_ = json.Unmarshal(row.ToolCalls, &tools)
		for _, tool := range tools {
			if len(tool.Usage) > 0 && string(tool.Usage) != "null" {
				usage = schema.TranscriptUsagePresent
			}
		}
		for _, rawPart := range row.ContentParts {
			var part struct {
				Type  schema.TurnPartType `json:"type"`
				Image *struct {
					OmittedReason string `json:"omittedReason"`
				} `json:"image"`
			}
			if err := json.Unmarshal(rawPart, &part); err != nil {
				continue
			}
			if part.Type == schema.TurnPartTypeImage && part.Image != nil && part.Image.OmittedReason != "" {
				s.omittedImages++
			}
		}
	}
	if err := s.close(']'); err != nil {
		return partitionLayout{}, err
	}
	return partitionLayout{Turns: byteSpan{Start: start, End: s.dec.InputOffset()}, Present: true, StoredTurns: stored, UsagePresent: usage}, nil
}

func (s *oracleLayoutScanner) skip() (skippedValue, error) {
	var raw json.RawMessage
	if err := s.dec.Decode(&raw); err != nil {
		return skippedValue{}, err
	}
	end := s.dec.InputOffset()
	return skippedValue{bytes: raw, span: byteSpan{Start: end - int64(len(raw)), End: end}}, nil
}

func (s *oracleLayoutScanner) open(delim json.Delim) (int64, error) {
	token, err := s.dec.Token()
	if err != nil {
		return 0, err
	}
	if token != delim {
		return 0, fmt.Errorf("expected %q", rune(delim))
	}
	return s.dec.InputOffset() - 1, nil
}

func (s *oracleLayoutScanner) close(delim json.Delim) error {
	token, err := s.dec.Token()
	if err != nil {
		return err
	}
	if token != delim {
		return fmt.Errorf("expected %q", rune(delim))
	}
	return nil
}

func (s *oracleLayoutScanner) members(fn func(key string) error) error {
	_, err := s.object(fn)
	return err
}

func (s *oracleLayoutScanner) object(fn func(key string) error) (byteSpan, error) {
	start, err := s.open('{')
	if err != nil {
		return byteSpan{}, fmt.Errorf("an object is required: %w", err)
	}
	for s.dec.More() {
		token, err := s.dec.Token()
		if err != nil {
			return byteSpan{}, err
		}
		key, ok := token.(string)
		if !ok {
			return byteSpan{}, errors.New("an object member name is required")
		}
		if err := fn(key); err != nil {
			return byteSpan{}, err
		}
	}
	if err := s.close('}'); err != nil {
		return byteSpan{}, err
	}
	return byteSpan{Start: start, End: s.dec.InputOffset()}, nil
}

func assertLayoutEquivalent(t testing.TB, doc []byte) {
	t.Helper()
	got, gotErr := scanContentLayout(doc)
	want, wantErr := scanContentLayoutOracle(doc)
	if (gotErr != nil) != (wantErr != nil) {
		t.Fatalf("error mismatch: got=%v want=%v (doc=%q)", gotErr, wantErr, doc)
	}
	if gotErr == nil && !reflect.DeepEqual(got, want) {
		t.Fatalf("layout mismatch:\ngot:  %+v\nwant: %+v\ndoc:  %q", got, want, doc)
	}
}

func TestLayoutScanEquivalence(t *testing.T) {
	cases := loadLayoutScanEquivalenceCases(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			assertLayoutEquivalent(t, c.bytes(t))
		})
	}
}

func FuzzLayoutScanEquivalence(f *testing.F) {
	cases := loadLayoutScanEquivalenceCases(f)
	for _, c := range cases {
		f.Add(c.bytes(f))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		assertLayoutEquivalent(t, data)
	})
}
