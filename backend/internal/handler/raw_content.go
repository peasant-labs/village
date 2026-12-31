package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/peasant-labs/schema"
)

type contentBoundaryMode uint8

const (
	contentPublication contentBoundaryMode = iota
	contentStoredRead
)

// contentWireLimitBytes is the general transcript content wire budget, matching
// the schema's 128 MiB detail and transcript raw documents. It bounds both a
// publication upload and a stored read, so content accepted on publish is also
// servable on read.
const contentWireLimitBytes = 128 << 20

// retainedUnknownEnvelopeBytes is the envelope cap of content that carries
// retained unread parts. Retained evidence keeps this smaller bound (its payload
// inspection uses the same per-document bound) while the general transcript
// boundary is contentWireLimitBytes. diagnostics.partial alone does not select
// it: a producer that read a session partially but sent no unread part has
// nothing for the inspection to work through.
const retainedUnknownEnvelopeBytes = 8 << 20

const contentWireDepth = 64

type contentBoundary struct {
	shape     EnvelopeShape
	canonical *schema.SessionDetailPayload
	observed  bool
}

// contentTooLargeError is content over one of the two limits above. Its text is
// the scanner's, which a stored read keeps. A publish answers with
// publishTooLargeMessage instead.
type contentTooLargeError struct {
	// unreadParts reports that the limit is the one for retained unread parts.
	unreadParts bool
	err         error
}

func (e *contentTooLargeError) Error() string { return e.err.Error() }
func (e *contentTooLargeError) Unwrap() error { return e.err }

// publishTooLargeMessage tells the person who published how large the transcript
// is and what the limit is. inParts is a publish whose parts were uploaded before
// it, so "uploaded" would be wrong.
//
// Peasant has left unread parts out of every publish since v0.40.0, so an upload
// that carries them comes from an older version. An updated one sends less, and
// what it sends has the general limit.
func publishTooLargeMessage(size int64, unreadParts, inParts bool) string {
	outcome := "Nothing was uploaded."
	if inParts {
		outcome = "Nothing was published."
	}
	if unreadParts {
		return fmt.Sprintf("This transcript is too large for your version of Peasant to publish (%s). %s Update Peasant, then try again.", sizeOverLimit(size, retainedUnknownEnvelopeBytes), outcome)
	}
	return fmt.Sprintf("This transcript is too large to publish (%s), and the limit is %d MB. %s", sizeOverLimit(size, contentWireLimitBytes), contentWireLimitBytes>>20, outcome)
}

// publishTooLargeUnmeasured answers a publish refused before its transcript was
// read, so neither its size nor its unread parts are known.
var publishTooLargeUnmeasured = fmt.Sprintf("This transcript is too large to publish. The limit is %d MB. Nothing was published.", contentWireLimitBytes>>20)

// sizeOverLimit writes a size that is over limit in whole MB. When that would
// read as the limit itself, it adds one decimal and rounds up.
func sizeOverLimit(size, limit int64) string {
	const mb = 1 << 20
	if whole := (size + mb/2) / mb; whole*mb > limit {
		return fmt.Sprintf("%d MB", whole)
	}
	tenths := (size*10 + mb - 1) / mb
	return fmt.Sprintf("%d.%d MB", tenths/10, tenths%10)
}

// validateContentBoundary dispatches from original bytes, never from a failed
// strict decode. Historical formats remain historical; Pi identity, trusted Pi
// context, and structural new-evidence presence always require the public root.
func validateContentBoundary(raw []byte, knownHarness string, mode contentBoundaryMode) (contentBoundary, error) {
	var result contentBoundary
	trimmed := bytes.TrimSpace(raw)
	knownPi := knownHarness == string(schema.HarnessPi)
	policy := schema.RawJSONPathPolicy{
		MaxDocumentBytes:       contentWireLimitBytes,
		MaxDocumentDepth:       contentWireDepth,
		OpaqueMetadataPointers: []string{"/nativeMetadata/*/data", "/sessionDetail/nativeMetadata/*/data"},
	}
	if len(raw) > policy.MaxDocumentBytes {
		return result, &contentTooLargeError{err: schema.ScanRawJSONDocument(raw, policy)}
	}
	jsonShaped := len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
	if !jsonShaped && !knownPi {
		// Opaque publication/raw pull predates typed content. This is decided
		// before parsing, never used as a fallback for malformed JSON.
		return result, nil
	}
	documents := [][]byte{raw}
	if jsonShaped && !json.Valid(raw) {
		documents = nil
		for _, line := range bytes.Split(raw, []byte("\n")) {
			if len(bytes.TrimSpace(line)) > 0 {
				documents = append(documents, line)
			}
		}
	}
	for _, document := range documents {
		if err := schema.ScanRawJSONDocument(document, policy); err != nil {
			return result, err
		}
	}
	result.shape = sniffShape(trimmed)
	if len(documents) > 1 {
		result.shape = ShapeRawJSONL
	}
	var root map[string]json.RawMessage
	envelopeAlias := false
	if result.shape != ShapeRawJSONL {
		if err := json.Unmarshal(raw, &root); err != nil {
			return result, err
		}
		for key := range root {
			if strings.EqualFold(key, "sessionDetail") {
				result.shape = ShapeEnvelope
				envelopeAlias = envelopeAlias || key != "sessionDetail"
			}
			if key != "contractVersion" && strings.EqualFold(key, "contractVersion") {
				result.shape = ShapeEnvelope
				envelopeAlias = true
			}
		}
	}
	detailRaw := json.RawMessage(raw)
	if result.shape == ShapeEnvelope {
		detailRaw = root["sessionDetail"]
	}
	var detail map[string]json.RawMessage
	_ = json.Unmarshal(detailRaw, &detail)
	strict := envelopeAlias || publicEvidencePresence(detail)
	piIdentity := publicPiIdentity(detail)
	strict = strict || knownPi || piIdentity || publicCanonicalHarness(detail)
	if strict {
		if knownPi || piIdentity {
			var harness string
			_ = json.Unmarshal(detail["harness"], &harness)
			if harness != string(schema.HarnessPi) {
				return result, fmt.Errorf("Pi content validation failed in handler.validateContentBoundary before decoding or storage because Pi identity or trusted context disagrees with the canonical public harness; no content was served or written; republish a complete Pi session detail without changing its harness")
			}
		}
		// Content that carries retained unread parts keeps its own smaller
		// envelope cap while the general transcript boundary is
		// contentWireLimitBytes. The bytes decide, not the retained_unknown_v1
		// capability: that one is also required by diagnostics alone, and the
		// typed payload drops a part sent outside its published place. The
		// refusal is the same scanner message the general boundary produces. It comes
		// before the decode, which refuses one oversized part without naming a size.
		if len(raw) > retainedUnknownEnvelopeBytes && carriesRetainedUnknown(raw) {
			return result, &contentTooLargeError{
				unreadParts: true,
				err:         schema.ScanRawJSONDocument(raw, schema.RawJSONPathPolicy{MaxDocumentBytes: retainedUnknownEnvelopeBytes, MaxDocumentDepth: contentWireDepth}),
			}
		}
		var payload schema.SessionDetailPayload
		var err error
		if result.shape == ShapeEnvelope {
			var envelope schema.TranscriptContent
			envelope, err = schema.DecodeTranscriptContentRaw(raw)
			if err == nil {
				payload = *envelope.SessionDetail
			}
		} else {
			payload, err = schema.DecodeSessionDetailPayloadRaw(raw)
		}
		if err != nil {
			return result, err
		}
		// New evidence never receives the historical non-assistant allowance.
		if err := validateObservedModelEvidence(&payload); err != nil {
			return result, err
		}
		// Stored thinking-level values must still be canonical and bounded
		// before migrate-on-read serves or rewrites them; publication validates
		// the full producer rule in requireSupportedContentForHarness.
		if mode == contentStoredRead {
			if err := validateThinkingLevelValues(&payload); err != nil {
				return result, err
			}
		}
		result.canonical = &payload
		return result, nil
	}
	// Public envelopes/bare detail nested in legacy records cannot be projected
	// into role/content and silently lose evidence. Inspect JSON structure only,
	// never the text in provider content or tool arguments/results.
	for _, document := range documents {
		var value any
		decoder := json.NewDecoder(bytes.NewReader(document))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return result, err
		}
		if embeddedPublicRoot(value, result.shape != ShapeRawJSONL) {
			return result, fmt.Errorf("transcript routing failed in handler.validateContentBoundary before legacy projection because public detail was embedded in legacy records; no content was served, rewritten or written; republish one public content envelope and retry")
		}
	}
	observed, err := inspectObservedModelMembers(raw)
	if err != nil {
		return result, err
	}
	result.observed = observed
	if observed {
		var payload schema.SessionDetailPayload
		if err := json.Unmarshal(detailRaw, &payload); err != nil {
			return result, err
		}
		if mode == contentPublication {
			err = validateObservedModelEvidence(&payload)
		} else {
			err = validateObservedModelValues(&payload)
		}
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func publicPiIdentity(detail map[string]json.RawMessage) bool {
	for _, key := range []string{"harness", "provider", "modelHarness"} {
		var harness string
		if json.Unmarshal(detail[key], &harness) == nil && harness == string(schema.HarnessPi) {
			return true
		}
	}
	return false
}

// A declared canonical harness is itself a claim to the current wire shape:
// content that names its harness in bestiary's known set must pass strict
// canonical validation even when it carries no usage/native-metadata marker.
// Sparse legacy payloads (no harness, or a provider-keyed value) remain legacy.
func publicCanonicalHarness(detail map[string]json.RawMessage) bool {
	var declared schema.Harness
	if json.Unmarshal(detail["harness"], &declared) != nil {
		return false
	}
	for _, known := range schema.Harnesses() {
		if declared == known {
			return true
		}
	}
	return false
}

// Only public structural paths participate. Presence includes null and empty
// values; deriving this from typed capabilities would erase those markers.
func publicEvidencePresence(detail map[string]json.RawMessage) (strict bool) {
	_, strict = detail["nativeMetadata"]
	for key := range detail {
		if strings.EqualFold(key, "retainedUnknown") || strings.EqualFold(key, "diagnostics") || strings.EqualFold(key, "nativeMetadata") || thinkingLevelMember(key) {
			strict = true
		}
	}
	var turns []map[string]json.RawMessage
	_ = json.Unmarshal(detail["turns"], &turns)
	for _, turn := range turns {
		for key := range turn {
			if thinkingLevelMember(key) {
				strict = true
			}
		}
		if _, ok := turn["usage"]; ok {
			strict = true
		}
		if _, ok := turn["sourceEntryRef"]; ok {
			strict = true
		}
		var tools []map[string]json.RawMessage
		_ = json.Unmarshal(turn["toolCalls"], &tools)
		for _, tool := range tools {
			for _, key := range []string{"usage", "callEntryRef", "resultEntryRef"} {
				if _, ok := tool[key]; ok {
					strict = true
				}
			}
			if _, ok := tool["namespace"]; ok {
				strict = true
			}
		}
	}
	return strict
}

// thinkingLevelMember reports a session or turn thinking-level member under any
// casing, so level-bearing content always takes the strict public decode and
// cannot be projected through a legacy path that would drop it. The in-session
// history is included: a non-empty history is presence-bearing evidence too.
func thinkingLevelMember(key string) bool {
	return strings.EqualFold(key, "thinkingLevel") || strings.EqualFold(key, "thinkingLevelRaw") || strings.EqualFold(key, "thinkingLevelHistory")
}

func embeddedPublicRoot(value any, allowRoot bool) bool {
	switch node := value.(type) {
	case map[string]any:
		if !allowRoot && publicRootShape(node) {
			return true
		}
		for key, child := range node {
			if opaqueProviderChild(node, key, child) {
				continue
			}
			// The one outer envelope and its detail are not embedded records.
			if embeddedPublicRoot(child, allowRoot && key == "sessionDetail") {
				return true
			}
		}
	case []any:
		for _, child := range node {
			if embeddedPublicRoot(child, false) {
				return true
			}
		}
	}
	return false
}

// A reserved-looking application key is not sufficient to identify a public
// transcript. Container shape and envelope discriminators establish that role.
func publicRootShape(node map[string]any) bool {
	for key, value := range node {
		if strings.EqualFold(key, "retainedUnknown") || strings.EqualFold(key, "diagnostics") {
			return true
		}
		if strings.EqualFold(key, "sessionDetail") {
			if key != "sessionDetail" {
				return true
			}
			if detail, ok := value.(map[string]any); ok && publicRootShape(detail) {
				return true
			}
		}
		if strings.EqualFold(key, "kind") && value == string(schema.ContentKindSessionDetail) {
			return true
		}
	}
	if value, present := node["turns"]; present {
		if value == nil {
			return true
		}
		if _, array := value.([]any); array {
			return true
		}
	}
	if node["harness"] == string(schema.HarnessPi) {
		return true
	}
	if node["kind"] == string(schema.ContentKindSessionDetail) {
		return true
	}
	if detail, object := node["sessionDetail"].(map[string]any); object {
		if _, version := node["contractVersion"].(string); version {
			return true
		}
		if _, metadata := detail["nativeMetadata"]; metadata {
			return true
		}
		return publicRootShape(detail)
	}
	return false
}

func legacyMessageShape(node map[string]any) bool {
	// Native roles (for example model/developer) need not be canonical roles.
	// Recognition follows message structure, not a second public-role validator.
	_, role := node["role"].(string)
	_, content := node["content"]
	_, parts := node["parts"]
	return role && (content || parts)
}

// These are provider payload boundaries, not arbitrary key-name exemptions.
// The syntax scanner still visits these values and rejects duplicate keys; only
// public-root discovery stops here, preserving native tool data as opaque data.
func opaqueProviderChild(node map[string]any, key string, child any) bool {
	if legacyMessageShape(node) && (key == "content" || key == "parts" || key == "toolCalls" || key == "tool_calls") {
		return true
	}
	if key == "message" {
		if message, ok := child.(map[string]any); ok && legacyMessageShape(message) {
			return true
		}
	}
	typeName, _ := node["type"].(string)
	switch typeName {
	case "tool_use", "tool_result", "toolCall", "function_call", "function_call_output":
		switch key {
		case "input", "arguments", "result", "output", "content":
			return true
		}
	}
	return false
}
