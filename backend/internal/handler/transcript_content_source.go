package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/storage"
)

// This file is the content source of the positioned transcript reads: the one
// place that holds a stored generation's bytes, parses them, and decides which
// stored rows are served and what each one is called. A read handler asks the
// source for a partition and receives its served rows. No handler calls the
// cooking rule, and none reads a body to number a row.
//
// Order of work, per generation:
//
//  1. The existing encrypted read authenticates and decrypts the stored object
//     once (readEncryptedTranscript), and the bytes are normalized to the
//     canonical envelope without writing anything.
//  2. One structural pass records where the session detail, each partition's
//     turn array and the served harness lie in those bytes.
//  3. A partition is indexed on first use, from the held bytes: the stored
//     turns are captured once, schema.CookTranscriptRows decides membership
//     and numbers every kept row, and only the verdicts, the served order, the
//     numbers and the byte ranges survive. The captured turns are released.
//
// A main read and a history read of one generation therefore share one
// decryption and one structural pass; each partition is cooked once, with its
// own numbering state.

// errUncookable is the refusal for a partition whose rows cannot be cooked and
// numbered. The answer is a 500 that names the operation and carries no
// partial body. The wrapped cause (a row position, never content) is for the
// operator's log and is not part of the served copy.
var errUncookable = errors.New("transcript rows could not be numbered in handler.transcriptIndex.Partition while indexing a stored partition; nothing was served for this partition and no partial body was produced; the stored transcript needs an operator's attention, so retry later or ask its owner to republish")

// errPartitionAbsent reports a partition key the generation does not hold: a
// history section beyond the recorded sections, or a main key that names one.
var errPartitionAbsent = errors.New("the transcript holds no such partition in handler.transcriptIndex.Partition; nothing was indexed; request a partition the header lists")

// contentGeneration names one generation of stored content by its revision.
// String is the only source of a revision string.
type contentGeneration int64

func (g contentGeneration) String() string { return strconv.FormatInt(int64(g), 10) }

// turnBytesReader returns the bytes of served turns from the held document. A
// range is a pair of offsets the index recorded; the reader never searches.
type turnBytesReader interface {
	ReadTurnBytes(ctx context.Context, start, end int64) ([]byte, error)
}

// partitionKey identifies one index inside one generation. Section is
// meaningful only for Kind == history and is -1 otherwise, so a main key can
// never resolve a section's index.
type partitionKey struct {
	Kind    schema.TranscriptSegmentPartitionKind
	Section int
}

func mainPartitionKey() partitionKey {
	return partitionKey{Kind: schema.TranscriptPartitionMain, Section: -1}
}

func historyPartitionKey(section int) partitionKey {
	return partitionKey{Kind: schema.TranscriptPartitionHistory, Section: section}
}

// partitionByteRange is where one partition's turn array lies in the held
// bytes: [Start, End), the array's own brackets included.
type partitionByteRange struct {
	Key        partitionKey
	Start, End int64
}

// indexedTurn is one served row. Rows are held in served order, so a row's
// index in partitionIndex.Rows is its served position and is the only
// coordinate a wire shape uses. Everything else was decided by the one pass
// that held the parsed turn, so nothing below re-reads a body.
type indexedTurn struct {
	// Stored is the row's position in the stored order, the index into
	// partitionIndex.Verdict.
	Stored int
	// ServedPosition equals the row's index in partitionIndex.Rows.
	ServedPosition int
	// DisplayNumber is the producer-assigned number, never empty for a served row.
	DisplayNumber string
	// Start and End bound the turn object in the held bytes.
	Start, End int64
	// Role, ConversationTurn and ByteLength are what the segment cut and the
	// window need; they come from the turn decoded with the cooked one.
	Role             schema.Role
	Depth            int
	ConversationTurn bool
	ByteLength       int
	// RecordedIndex is the turn's own index member, kept apart from its position.
	RecordedIndexState schema.TranscriptRecordedIndexState
	RecordedIndex      *int
}

// partitionIndex is one partition's view: the served rows and, by stored
// position, the verdict on every stored row.
type partitionIndex struct {
	Rows                   []indexedTurn
	Verdict                []schema.CookedTurn
	Refs                   []schema.PositionedSegmentRef
	Positions              []positionRef
	TotalSegments          int
	TotalConversationTurns *int
	Native                 []schema.NativeMetadataRecord
	UsagePresent           schema.TranscriptUsagePresence
	// TotalTurns is the number of served rows.
	TotalTurns int

	// memory is the estimated bytes this index holds, set once when it is
	// built. See partitionIndex.estimateMemory.
	memory int64
}

// The per-element sizes the memory estimate counts. They are the in-memory
// sizes of the slice elements a built index keeps, so a partition of many
// short turns is weighed by its row count and not only by its bytes.
const (
	indexedTurnBytes   = int64(unsafe.Sizeof(indexedTurn{}))
	cookedTurnBytes    = int64(unsafe.Sizeof(schema.CookedTurn{}))
	segmentRefBytes    = int64(unsafe.Sizeof(schema.PositionedSegmentRef{}))
	conversationBytes  = int64(unsafe.Sizeof(schema.ConversationTurnSpan{}))
	positionRefBytes   = int64(unsafe.Sizeof(positionRef{}))
	nativeRecordBytes  = int64(unsafe.Sizeof(schema.NativeMetadataRecord{}))
	historySectionSize = int64(unsafe.Sizeof(schema.TranscriptHistorySection{}))
	partitionHeadBytes = int64(unsafe.Sizeof(partitionIndex{}))
	intBytes           = int64(unsafe.Sizeof(int(0)))
	// smallAllocBytes is the 16-byte floor for small heap allocations so 8-byte
	// int targets and short strings are not rounded down below the allocator's
	// small-object size class.
	smallAllocBytes int64 = 16
)

func allocEstimate(size int64) int64 {
	if size <= 0 {
		return 0
	}
	if size < smallAllocBytes {
		return smallAllocBytes
	}
	return size
}

// estimateMemory is the bytes a built index keeps alive beyond the held
// document: its slices at capacity, each row's display number and recorded
// index, each segment's conversation span and FirstTurn/LastTurn targets when
// set, and the decoded native metadata. Decoded native records are weighed at
// twice their stored JSON, a conservative allowance for the strings and maps
// decoding allocates.
//
// Calibration reference: operational peak RSS target of at most 1.5x the
// whole-document read (GET /content) at two concurrent first loads, on a 32 GiB
// instance. Error bound: remaining uncounted runtime overhead (map headers,
// slice headers, and pointer-scan rounding above 16 bytes) is a few percent of
// the retained index weight, not a multiple; strings shared between a row and
// its verdict are counted once.
func (p *partitionIndex) estimateMemory(nativeJSON int64) int64 {
	n := partitionHeadBytes + allocEstimate(intBytes) // the struct and TotalConversationTurns
	n += int64(cap(p.Rows)) * indexedTurnBytes
	for _, row := range p.Rows {
		n += allocEstimate(int64(len(row.DisplayNumber)))
		if row.RecordedIndex != nil {
			n += allocEstimate(intBytes)
		}
	}
	n += int64(cap(p.Verdict)) * cookedTurnBytes
	n += int64(cap(p.Refs)) * segmentRefBytes
	for _, ref := range p.Refs {
		if ref.ConversationTurns != nil {
			n += allocEstimate(conversationBytes)
		}
		if ref.FirstTurn != nil {
			n += allocEstimate(intBytes)
		}
		if ref.LastTurn != nil {
			n += allocEstimate(intBytes)
		}
	}
	n += int64(cap(p.Positions)) * positionRefBytes
	n += int64(cap(p.Native))*nativeRecordBytes + 2*nativeJSON
	return n
}

// positionRef identifies a segment's inclusive range in served order.
type positionRef struct {
	Ordinal             int
	SourceFirstPosition int
	SourceLastPosition  int
}

// cookRowsFunc is the cooking rule. Production is schema.CookTranscriptRows.
type cookRowsFunc func(turns []schema.TranscriptCookTurn, harness schema.Harness) ([]schema.CookedTurn, error)

// transcriptIndex is the content source for one generation.
type transcriptIndex struct {
	Revision         contentGeneration
	ContentHash      storage.ContentHash // authenticated plaintext hash, whether or not the row has a durable identity
	Durable          bool
	Harness          schema.Harness // the served harness; the cooking rule's producer class
	ModelProvider    string
	OmittedImages    int
	Validation       schema.TranscriptReadValidation
	ContractVersion  schema.PushContractVersion
	Transport        schema.TranscriptReadTransport
	ContentSessionID *string
	NativePresence   schema.TranscriptNativePresence
	Header           schema.TranscriptSessionHeader
	History          []schema.TranscriptHistorySection
	RetainedEvidence *schema.TranscriptRetainedState
	// Bytes is the canonical plaintext, one copy per generation.
	Bytes []byte
	// Ranges holds one entry per partition, recorded by the structural pass.
	Ranges []partitionByteRange

	layout contentLayout
	cook   cookRowsFunc

	mu         sync.Mutex
	Partitions map[partitionKey]*partitionIndex // built lazily per partition and section

	// metadataMemory is the estimated bytes of the decoded header and history
	// summaries, fixed when the index is made. partitionMemory is the sum of
	// the built partitions' estimates; it only grows.
	metadataMemory  int64
	partitionMemory atomic.Int64
}

// retainedWeight is what the content cache weighs this generation at: the
// held document plus every index built from it so far. It grows as partitions
// are built and is read without the index's lock.
func (x *transcriptIndex) retainedWeight() int64 {
	return int64(len(x.Bytes)) + x.metadataMemory + x.partitionMemory.Load()
}

// openedTranscript pairs an index with a reader over its bytes.
type openedTranscript struct {
	Index     *transcriptIndex
	Bytes     turnBytesReader
	Reloaded  bool
	SourceRow sqlc.Transcript
}

// transcriptIndexInput is what the source needs about one generation.
type transcriptIndexInput struct {
	Revision      contentGeneration
	ContentHash   storage.ContentHash
	Durable       bool
	ModelProvider string
	Bytes         []byte
	Validation    schema.TranscriptReadValidation
	Transport     schema.TranscriptReadTransport
	// Cook is the cooking rule; nil selects the production rule.
	Cook cookRowsFunc
}

// newTranscriptIndex parses the structure of one canonical generation once and
// holds its bytes. It cooks nothing: partitions are indexed on first use. The
// input bytes are held, not copied.
func newTranscriptIndex(in transcriptIndexInput) (*transcriptIndex, error) {
	layout, err := scanContentLayout(in.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUncookable, err)
	}
	cook := in.Cook
	if cook == nil {
		cook = schema.CookTranscriptRows
	}
	index := &transcriptIndex{
		Revision:      in.Revision,
		ContentHash:   in.ContentHash,
		Durable:       in.Durable,
		Harness:       canonicalHarness(layout.Harness),
		ModelProvider: in.ModelProvider,
		OmittedImages: layout.OmittedImages,
		Validation:    in.Validation,
		Transport:     in.Transport,
		Bytes:         in.Bytes,
		layout:        layout,
		cook:          cook,
		Partitions:    make(map[partitionKey]*partitionIndex),
	}
	var envelope struct {
		ContractVersion schema.PushContractVersion `json:"contractVersion"`
		SessionDetail   struct {
			NativeMetadata  []json.RawMessage `json:"nativeMetadata"`
			RetainedUnknown []json.RawMessage `json:"retainedUnknown"`
			Diagnostics     json.RawMessage   `json:"diagnostics"`
		} `json:"sessionDetail"`
	}
	// The envelope metadata and the header are read from a view without the
	// turn arrays: neither reads a turn, and the arrays are most of the bytes.
	view, viewDetail := layout.metadataView(in.Bytes)
	if err := json.Unmarshal(view, &envelope); err != nil {
		return nil, fmt.Errorf("%w: envelope metadata could not be read", errUncookable)
	}
	index.ContractVersion = envelope.ContractVersion
	// The header projection refuses a detail that is not valid UTF-8 anywhere,
	// turns included; the view no longer holds the turns, so their bytes are
	// checked here to keep that refusal. JSON syntax was checked by the
	// structural pass.
	if !utf8.Valid(index.SessionDetail()) {
		return nil, fmt.Errorf("%w: header metadata could not be projected", errUncookable)
	}
	index.Header, err = schema.NewTranscriptSessionHeader(view[viewDetail.Start:viewDetail.End])
	if err != nil {
		return nil, fmt.Errorf("%w: header metadata could not be projected", errUncookable)
	}
	index.ContentSessionID = index.Header.ID
	index.NativePresence = schema.TranscriptNativeAbsent
	if len(envelope.SessionDetail.NativeMetadata) != 0 {
		index.NativePresence = schema.TranscriptNativePresent
	}
	retained := schema.TranscriptRetainedAbsent
	if len(envelope.SessionDetail.RetainedUnknown) != 0 || len(envelope.SessionDetail.Diagnostics) != 0 && string(envelope.SessionDetail.Diagnostics) != "null" {
		retained = schema.TranscriptRetainedDeferred
	}
	index.RetainedEvidence = &retained
	for i, section := range layout.History {
		if section.Native.End > section.Native.Start {
			var records []json.RawMessage
			if json.Unmarshal(in.Bytes[section.Native.Start:section.Native.End], &records) == nil && len(records) > 0 {
				index.NativePresence = schema.TranscriptNativePresent
			}
		}
		index.History = append(index.History, schema.TranscriptHistorySection{Index: i, State: section.State, TotalTurns: section.StoredTurns, UsagePresent: section.UsagePresent})
	}
	// The header is a projection of the metadata view, so the view's detail
	// span bounds its decoded strings.
	index.metadataMemory = (viewDetail.End - viewDetail.Start) + int64(cap(index.History))*historySectionSize
	index.Ranges = append(index.Ranges, partitionByteRange{Key: mainPartitionKey(), Start: layout.Main.Turns.Start, End: layout.Main.Turns.End})
	for section, history := range layout.History {
		index.Ranges = append(index.Ranges, partitionByteRange{Key: historyPartitionKey(section), Start: history.Turns.Start, End: history.Turns.End})
	}
	return index, nil
}

// Representation derives the viewer-scoped projection without storing it in
// the generation cache, which is deliberately shared by different viewers.
func (x *transcriptIndex) Representation(viewer schema.TranscriptViewerProjection, repositoryWithheld bool, native schema.TranscriptNativePresence) string {
	harness := ""
	if x.Header.Harness != nil {
		harness = *x.Header.Harness
	}
	return schema.TranscriptRepresentation(schema.TranscriptRepresentationInputs{
		RepresentationVersion: schema.RepresentationVersion,
		CutVersion:            schema.CutVersion,
		Revision:              x.Revision.String(),
		Validation:            x.Validation,
		Harness:               harness,
		ModelProvider:         x.ModelProvider,
		ContractVersion:       x.ContractVersion,
		ViewerProjection:      viewer,
		RepositoryWithheld:    repositoryWithheld,
		NativePresence:        native,
	})
}

// SessionDetail is the served session detail object, a view into the held
// bytes. The caller must not modify it.
func (x *transcriptIndex) SessionDetail() json.RawMessage {
	return x.Bytes[x.layout.Detail.Start:x.layout.Detail.End]
}

// HistorySections is the number of earlier-history sections the generation
// records, in stored order.
func (x *transcriptIndex) HistorySections() int { return len(x.layout.History) }

// ReadTurnBytes returns the held bytes in [start, end) as a view. The range
// must lie inside the document.
func (x *transcriptIndex) ReadTurnBytes(ctx context.Context, start, end int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if start < 0 || end < start || end > int64(len(x.Bytes)) {
		return nil, fmt.Errorf("turn bytes were requested outside the held document in handler.transcriptIndex.ReadTurnBytes (start %d, end %d, held %d bytes); nothing was read; request a range the index recorded", start, end, len(x.Bytes))
	}
	return x.Bytes[start:end], nil
}

// Partition returns the index of one partition, building it from the held
// bytes on first use. The cooking pass runs once per partition for the life of
// the index; a failure is not remembered, so a later call repeats it and
// refuses the same way. Concurrent first calls build once.
type transcriptBuildReserve func() (func(), error)

func noTranscriptBuildReserve() (func(), error) { return func() {}, nil }

func (x *transcriptIndex) Partition(key partitionKey, reserve transcriptBuildReserve) (*partitionIndex, error) {
	layout, ok := x.partitionLayout(key)
	if !ok {
		return nil, errPartitionAbsent
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if built, ok := x.Partitions[key]; ok {
		return built, nil
	}
	release, err := reserve()
	if err != nil {
		return nil, err
	}
	defer release()
	built, err := x.buildPartition(layout)
	if err != nil {
		return nil, err
	}
	// Counted before the reservation is released, so the release can charge
	// the cache for this index.
	x.partitionMemory.Add(built.memory)
	x.Partitions[key] = built
	return built, nil
}

func (x *transcriptIndex) partitionLayout(key partitionKey) (partitionLayout, bool) {
	switch {
	case key == mainPartitionKey():
		return x.layout.Main, true
	case key.Kind == schema.TranscriptPartitionHistory && key.Section >= 0 && key.Section < len(x.layout.History):
		return x.layout.History[key.Section], true
	default:
		return partitionLayout{}, false
	}
}

// buildPartition is the entry-build pass for one partition. It captures the
// stored turns once, cooks them, and keeps only per-row facts.
func (x *transcriptIndex) buildPartition(layout partitionLayout) (*partitionIndex, error) {
	if !layout.Present {
		zero := 0
		empty := &partitionIndex{Rows: []indexedTurn{}, Verdict: []schema.CookedTurn{}, Refs: []schema.PositionedSegmentRef{}, Positions: []positionRef{}, TotalConversationTurns: &zero, UsagePresent: schema.TranscriptUsageUnknown}
		empty.memory = empty.estimateMemory(0)
		return empty, nil
	}
	array := x.Bytes[layout.Turns.Start:layout.Turns.End]
	// The capture takes one session-detail-shaped object. Only the partition's
	// own turn array goes into it, so a partition never pays for the rest of
	// the document.
	capture := make([]byte, 0, len(array)+len(`{"turns":}`))
	capture = append(capture, `{"turns":`...)
	capture = append(capture, array...)
	capture = append(capture, '}')
	turns, err := schema.NewTranscriptCookTurns(capture)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUncookable, err)
	}
	verdict, err := x.cook(turns, x.Harness)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUncookable, err)
	}
	if len(verdict) != len(turns) {
		return nil, fmt.Errorf("%w: the cooking rule returned %d verdicts for %d stored turns in handler.transcriptIndex.buildPartition", errUncookable, len(verdict), len(turns))
	}

	rows := make([]indexedTurn, 0, len(turns))
	details := make([]schema.TurnDetail, 0, len(turns))
	usage := schema.TranscriptUsageUnknown
	cursor := layout.Turns.Start + 1 // after the array's opening bracket
	for stored, turn := range turns {
		start, end, next, err := x.locateTurn(cursor, stored == len(turns)-1)
		if err != nil {
			return nil, fmt.Errorf("%w: stored turn %d: %w", errUncookable, stored, err)
		}
		cursor = next
		cooked := verdict[stored]
		if cooked.Position != stored {
			return nil, fmt.Errorf("%w: the cooking rule reported position %d for stored turn %d in handler.transcriptIndex.buildPartition", errUncookable, cooked.Position, stored)
		}
		if !cooked.Keep {
			if cooked.ServedPosition != -1 || cooked.DisplayNumber != "" {
				return nil, fmt.Errorf("%w: the cooking rule numbered the removed stored turn %d in handler.transcriptIndex.buildPartition", errUncookable, stored)
			}
			continue
		}
		if cooked.ServedPosition != len(rows) || cooked.DisplayNumber == "" {
			return nil, fmt.Errorf("%w: the cooking rule gave stored turn %d served position %d and number %q where position %d and a number were expected in handler.transcriptIndex.buildPartition", errUncookable, stored, cooked.ServedPosition, cooked.DisplayNumber, len(rows))
		}
		detail := turn.Detail()
		details = append(details, detail)
		if detail.Usage != nil {
			usage = schema.TranscriptUsagePresent
		}
		for _, tool := range detail.ToolCalls {
			if tool.Usage != nil {
				usage = schema.TranscriptUsagePresent
			}
		}
		state, recorded := turn.RecordedIndex()
		rows = append(rows, indexedTurn{
			Stored:             stored,
			ServedPosition:     cooked.ServedPosition,
			DisplayNumber:      cooked.DisplayNumber,
			Start:              start,
			End:                end,
			Role:               detail.Role,
			Depth:              detail.Depth,
			ConversationTurn:   schema.IsConversationTurn(detail.Role, detail.EntryType, detail.Depth),
			ByteLength:         schema.TranscriptTurnByteLength(detail),
			RecordedIndexState: state,
			RecordedIndex:      recorded,
		})
	}
	if len(turns) != 0 && cursor != layout.Turns.End {
		return nil, fmt.Errorf("%w: the cooking rule captured %d turns where the structural pass located more in handler.transcriptIndex.buildPartition", errUncookable, len(turns))
	}
	cuts := schema.CutTranscriptSegments(details, schema.TranscriptSegmentBudgetBytes)
	refs := make([]schema.PositionedSegmentRef, 0, len(cuts))
	positions := make([]positionRef, 0, len(cuts))
	next := 0
	conversationTotal := 0
	for _, cut := range cuts {
		first, size := next, 0
		// Each turn's contract byte measure is positive. Consume exactly the
		// bytes the contract cut returned rather than applying the cut rule here.
		for next < len(rows) && size < cut.ByteLength {
			size += rows[next].ByteLength
			next++
		}
		if size != cut.ByteLength || next == first {
			return nil, fmt.Errorf("%w: the contract cut cannot be mapped to served rows", errUncookable)
		}
		last := next - 1
		ref := schema.PositionedSegmentRef{Index: cut.Index, SourceFirstPosition: first, SourceLastPosition: last, ByteLength: cut.ByteLength, ConversationTurns: cut.ConversationTurns}
		if rows[first].RecordedIndex != nil && rows[last].RecordedIndex != nil {
			ref.FirstTurn, ref.LastTurn = rows[first].RecordedIndex, rows[last].RecordedIndex
		}
		refs = append(refs, ref)
		positions = append(positions, positionRef{Ordinal: cut.Index, SourceFirstPosition: first, SourceLastPosition: last})
		conversationTotal += cut.ConversationTurns.Count
	}
	if next != len(rows) {
		return nil, fmt.Errorf("%w: the contract cut omitted served rows", errUncookable)
	}
	var native []schema.NativeMetadataRecord
	if layout.Native.End > layout.Native.Start {
		if err := json.Unmarshal(x.Bytes[layout.Native.Start:layout.Native.End], &native); err != nil {
			return nil, fmt.Errorf("%w: native metadata could not be decoded", errUncookable)
		}
	}
	built := &partitionIndex{Rows: rows, Verdict: verdict, Refs: refs, Positions: positions, Native: native, UsagePresent: usage, TotalTurns: len(rows), TotalSegments: len(refs), TotalConversationTurns: &conversationTotal}
	built.memory = built.estimateMemory(layout.Native.End - layout.Native.Start)
	return built, nil
}

// locateTurn finds where the next stored turn lies in the held bytes. The
// capture was taken from these same array bytes and decoded them element by
// element, so the next stored turn is the next array element: this walk skips
// the whitespace and the comma before it and the object itself, without
// copying the captured turn back out to compare it. The bytes passed the
// structural pass's JSON syntax check, so only strings and nesting matter.
func (x *transcriptIndex) locateTurn(cursor int64, last bool) (start, end, next int64, err error) {
	cursor = skipJSONSpace(x.Bytes, cursor)
	end, err = jsonObjectEnd(x.Bytes, cursor)
	if err != nil {
		return 0, 0, 0, err
	}
	next = skipJSONSpace(x.Bytes, end)
	if next >= int64(len(x.Bytes)) {
		return 0, 0, 0, errors.New("the turn array ended early in handler.transcriptIndex.locateTurn; the document was not indexed; report this as a defect")
	}
	want := byte(',')
	if last {
		want = ']'
	}
	if x.Bytes[next] != want {
		return 0, 0, 0, errors.New("the turn array has an unexpected separator in handler.transcriptIndex.locateTurn; the document was not indexed; report this as a defect")
	}
	return cursor, end, next + 1, nil
}

// jsonObjectEnd returns the offset just past the JSON object that starts at
// at. b must hold valid JSON from at onward.
func jsonObjectEnd(b []byte, at int64) (int64, error) {
	if at >= int64(len(b)) || b[at] != '{' {
		return 0, errors.New("a captured turn is not an object where the structural pass located it in handler.jsonObjectEnd; the document was not indexed; report this as a defect")
	}
	depth := 0
	for i := at; i < int64(len(b)); i++ {
		switch b[i] {
		case '"':
			for i++; i < int64(len(b)) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return i + 1, nil
			}
		}
	}
	return 0, errors.New("a captured turn does not end inside the held document in handler.jsonObjectEnd; the document was not indexed; report this as a defect")
}

func skipJSONSpace(b []byte, at int64) int64 {
	for at < int64(len(b)) {
		switch b[at] {
		case ' ', '\t', '\n', '\r':
			at++
		default:
			return at
		}
	}
	return at
}

// byteSpan is a half-open range of the held bytes.
type byteSpan struct{ Start, End int64 }

// partitionLayout locates one partition's turn array. Present is false when
// the document has no turn array for it (absent or null), an empty partition.
type partitionLayout struct {
	Turns        byteSpan
	Present      bool
	Native       byteSpan
	State        string
	StoredTurns  int
	UsagePresent schema.TranscriptUsagePresence
}

// contentLayout is what the structural pass learns about one generation.
type contentLayout struct {
	Detail        byteSpan
	Harness       string
	Main          partitionLayout
	History       []partitionLayout
	OmittedImages int
}

// metadataView returns a copy of document in which every turn array the
// structural pass located holds null instead, and the session detail's span in
// that copy. Only members named turns are replaced, so every other member, the
// member names and their order are as stored; a reader that does not read turns
// decodes the view exactly as it decodes the document.
func (l contentLayout) metadataView(document []byte) ([]byte, byteSpan) {
	spans := make([]byteSpan, 0, 1+len(l.History))
	if l.Main.Present {
		spans = append(spans, l.Main.Turns)
	}
	for _, section := range l.History {
		if section.Present {
			spans = append(spans, section.Turns)
		}
	}
	// The main turns may follow earlierHistory in the stored member order.
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	removed := int64(0)
	for _, span := range spans {
		removed += span.End - span.Start - int64(len("null"))
	}
	view := make([]byte, 0, int64(len(document))-removed)
	cursor := int64(0)
	for _, span := range spans {
		view = append(view, document[cursor:span.Start]...)
		view = append(view, "null"...)
		cursor = span.End
	}
	view = append(view, document[cursor:]...)
	// Every turn array lies inside the session detail.
	return view, byteSpan{Start: l.Detail.Start, End: l.Detail.End - removed}
}

// layoutScanner walks a document with a byte cursor so that offsets are exact
// and large turn arrays can be scanned in place without per-turn decoding.
type layoutScanner struct {
	doc           []byte
	pos           int
	omittedImages int
}

const layoutMaxNestingDepth = 10000

func scanContentLayout(document []byte) (contentLayout, error) {
	scanner := layoutScanner{doc: document}
	layout, err := scanner.envelope()
	if err != nil {
		return contentLayout{}, fmt.Errorf("the stored document has no indexable structure in handler.scanContentLayout: %w; nothing was indexed; republish the transcript", err)
	}
	scanner.skipWS()
	if scanner.pos != len(scanner.doc) {
		return contentLayout{}, errors.New("the stored document has content after its envelope in handler.scanContentLayout; nothing was indexed; republish the transcript")
	}
	layout.OmittedImages = scanner.omittedImages
	return layout, nil
}

func (s *layoutScanner) envelope() (contentLayout, error) {
	var layout contentLayout
	seenDetail := false
	err := s.members(0, func(key string) error {
		if key != "sessionDetail" {
			_, err := s.skip(1)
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

// detailHarnessKey is the sessionDetail member that names the producing harness. It is a
// payload field name, not a value of the actor-origin vocabulary.
const detailHarnessKey = "harness"

func (s *layoutScanner) detail(layout *contentLayout) (byteSpan, error) {
	seen := map[string]bool{}
	return s.object(1, func(key string) error {
		switch key {
		case detailHarnessKey, "turns", "earlierHistory", "nativeMetadata":
			if seen[key] {
				return fmt.Errorf("%s appears twice", key)
			}
			seen[key] = true
		default:
			_, err := s.skip(2)
			return err
		}
		switch key {
		case detailHarnessKey:
			raw, err := s.skip(2)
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
			partition, err := s.turnArray(2)
			partition.Native = layout.Main.Native
			layout.Main = partition
			return err
		case "nativeMetadata":
			value, err := s.skip(2)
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

func (s *layoutScanner) history(layout *contentLayout) error {
	s.skipWS()
	if s.consumeNull() {
		return nil // null: no sections
	}
	if s.pos >= len(s.doc) || s.doc[s.pos] != '[' {
		if s.pos < len(s.doc) {
			if err := s.skipValue(2); err != nil {
				return fmt.Errorf("earlierHistory: %w", err)
			}
		} else {
			return fmt.Errorf("earlierHistory: %w", io.ErrUnexpectedEOF)
		}
		return errors.New("earlierHistory is not an array")
	}
	s.pos++ // '['
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == ']' {
		s.pos++
		return nil
	}
	for {
		partition := partitionLayout{UsagePresent: schema.TranscriptUsageUnknown}
		seen := false
		if _, err := s.object(3, func(key string) error {
			if key == "state" {
				value, err := s.skip(4)
				if err == nil {
					_ = json.Unmarshal(value.bytes, &partition.State)
				}
				return err
			}
			if key == "nativeMetadata" {
				value, err := s.skip(4)
				if err == nil {
					partition.Native = value.span
				}
				return err
			}
			if key != "turns" {
				_, err := s.skip(4)
				return err
			}
			if seen {
				return errors.New("a history section has two turn arrays")
			}
			seen = true
			var err error
			prior := partition
			partition, err = s.turnArray(4)
			partition.State, partition.Native = prior.State, prior.Native
			return err
		}); err != nil {
			return fmt.Errorf("earlierHistory[%d]: %w", len(layout.History), err)
		}
		layout.History = append(layout.History, partition)
		s.skipWS()
		if s.pos >= len(s.doc) {
			return io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == ']' {
			s.pos++
			return nil
		}
		return fmt.Errorf("expected ',' or ']' at %d", s.pos)
	}
}

// storedTurnFacts is the part of one stored turn the structural pass reads. A
// turn whose members do not decode into it contributes nothing.
type storedTurnFacts struct {
	ContentParts []json.RawMessage `json:"contentParts"`
	Usage        json.RawMessage   `json:"usage"`
	ToolCalls    json.RawMessage   `json:"toolCalls"`
}

// turnArray reads one value that must be an array or null. Each turn is scanned
// directly in s.doc without allocating per-turn structs; turns with escaped or
// case-variant keys fall back to json.Unmarshal for that turn alone.
func (s *layoutScanner) turnArray(depth int) (partitionLayout, error) {
	s.skipWS()
	if s.consumeNull() {
		return partitionLayout{UsagePresent: schema.TranscriptUsageUnknown}, nil
	}
	if s.pos >= len(s.doc) {
		return partitionLayout{}, io.ErrUnexpectedEOF
	}
	if s.doc[s.pos] != '[' {
		if err := s.skipValue(depth); err != nil {
			return partitionLayout{}, err
		}
		return partitionLayout{}, errors.New("turns is not an array")
	}
	if depth >= layoutMaxNestingDepth {
		return partitionLayout{}, errors.New("exceeded max depth")
	}
	start := int64(s.pos)
	s.pos++ // '['
	// Count only typed image parts with a stated omission reason, before the
	// lazy cook so even a removed row or an unopened history contributes.
	usage := schema.TranscriptUsageUnknown
	stored := 0
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == ']' {
		s.pos++
		return partitionLayout{Turns: byteSpan{Start: start, End: int64(s.pos)}, Present: true, StoredTurns: 0, UsagePresent: usage}, nil
	}
	elemDepth := depth + 1
	for {
		s.skipWS()
		if s.pos >= len(s.doc) {
			return partitionLayout{}, io.ErrUnexpectedEOF
		}
		elemStart := s.pos
		stored++
		switch s.doc[s.pos] {
		case '{':
			turnUsage, turnOmitted, fallback, typeErr, err := s.scanTurnObject(elemDepth)
			if err != nil {
				return partitionLayout{}, err
			}
			if fallback {
				decodeTurnFactsFallback(s.doc[elemStart:s.pos], &usage, &s.omittedImages)
			} else if !typeErr {
				if turnUsage {
					usage = schema.TranscriptUsagePresent
				}
				s.omittedImages += turnOmitted
			}
		case 'n':
			if !s.consumeNull() {
				if err := s.skipValue(elemDepth); err != nil {
					return partitionLayout{}, err
				}
			}
		default:
			if err := s.skipValue(elemDepth); err != nil {
				return partitionLayout{}, err
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return partitionLayout{}, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == ']' {
			s.pos++
			return partitionLayout{Turns: byteSpan{Start: start, End: int64(s.pos)}, Present: true, StoredTurns: stored, UsagePresent: usage}, nil
		}
		return partitionLayout{}, fmt.Errorf("expected ',' or ']' at %d", s.pos)
	}
}

func decodeTurnFactsFallback(turnBytes []byte, usage *schema.TranscriptUsagePresence, omittedImages *int) {
	var row storedTurnFacts
	if err := json.Unmarshal(turnBytes, &row); err != nil {
		return
	}
	if len(row.Usage) > 0 && string(row.Usage) != "null" {
		*usage = schema.TranscriptUsagePresent
	}
	var tools []struct {
		Usage json.RawMessage `json:"usage"`
	}
	_ = json.Unmarshal(row.ToolCalls, &tools)
	for _, tool := range tools {
		if len(tool.Usage) > 0 && string(tool.Usage) != "null" {
			*usage = schema.TranscriptUsagePresent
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
			*omittedImages++
		}
	}
}

func (s *layoutScanner) scanTurnObject(depth int) (hasUsage bool, omitted int, fallback bool, typeErr bool, err error) {
	if depth >= layoutMaxNestingDepth {
		return false, 0, false, false, errors.New("exceeded max depth")
	}
	s.pos++ // '{'
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == '}' {
		s.pos++
		return false, 0, false, false, nil
	}
	var directUsage, toolUsage bool
	valDepth := depth + 1
	for {
		s.skipWS()
		kStart, kEnd, hasEscOrNonASCII, err := s.scanStringBytes()
		if err != nil {
			return false, 0, false, false, err
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, 0, false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] != ':' {
			return false, 0, false, false, fmt.Errorf("expected ':' at %d", s.pos)
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, 0, false, false, io.ErrUnexpectedEOF
		}
		if hasEscOrNonASCII {
			fallback = true
			if err := s.skipValue(valDepth); err != nil {
				return false, 0, false, false, err
			}
		} else {
			key := s.doc[kStart:kEnd]
			switch len(key) {
			case 5:
				if string(key) == "usage" {
					if s.consumeNull() {
						directUsage = false
					} else {
						if err := s.skipValue(valDepth); err != nil {
							return false, 0, false, false, err
						}
						directUsage = true
					}
				} else if asciiEqualFold(key, "usage") {
					fallback = true
					if err := s.skipValue(valDepth); err != nil {
						return false, 0, false, false, err
					}
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return false, 0, false, false, err
					}
				}
			case 9:
				if string(key) == "toolCalls" {
					if s.consumeNull() {
						toolUsage = false
					} else if s.doc[s.pos] == '[' {
						u, fb, err := s.scanToolCallsArray(valDepth)
						if err != nil {
							return false, 0, false, false, err
						}
						if fb {
							fallback = true
						}
						toolUsage = u
					} else {
						if err := s.skipValue(valDepth); err != nil {
							return false, 0, false, false, err
						}
						toolUsage = false
					}
				} else if asciiEqualFold(key, "toolCalls") {
					fallback = true
					if err := s.skipValue(valDepth); err != nil {
						return false, 0, false, false, err
					}
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return false, 0, false, false, err
					}
				}
			case 12:
				if string(key) == "contentParts" {
					if s.consumeNull() {
						omitted = 0
					} else if s.doc[s.pos] == '[' {
						o, fb, err := s.scanContentPartsArray(valDepth)
						if err != nil {
							return false, 0, false, false, err
						}
						if fb {
							fallback = true
						}
						omitted = o
					} else {
						if err := s.skipValue(valDepth); err != nil {
							return false, 0, false, false, err
						}
						typeErr = true
					}
				} else if asciiEqualFold(key, "contentParts") {
					fallback = true
					if err := s.skipValue(valDepth); err != nil {
						return false, 0, false, false, err
					}
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return false, 0, false, false, err
					}
				}
			default:
				if err := s.skipValue(valDepth); err != nil {
					return false, 0, false, false, err
				}
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, 0, false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == '}' {
			s.pos++
			return directUsage || toolUsage, omitted, fallback, typeErr, nil
		}
		return false, 0, false, false, fmt.Errorf("expected ',' or '}' at %d", s.pos)
	}
}

func (s *layoutScanner) scanToolCallsArray(depth int) (anyUsage bool, fallback bool, err error) {
	if depth >= layoutMaxNestingDepth {
		return false, false, errors.New("exceeded max depth")
	}
	s.pos++ // '['
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == ']' {
		s.pos++
		return false, false, nil
	}
	elemDepth := depth + 1
	for {
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == '{' {
			u, fb, err := s.scanToolCallObject(elemDepth)
			if err != nil {
				return false, false, err
			}
			if fb {
				fallback = true
			}
			if u {
				anyUsage = true
			}
		} else {
			if err := s.skipValue(elemDepth); err != nil {
				return false, false, err
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == ']' {
			s.pos++
			return anyUsage, fallback, nil
		}
		return false, false, fmt.Errorf("expected ',' or ']' at %d", s.pos)
	}
}

func (s *layoutScanner) scanToolCallObject(depth int) (hasUsage bool, fallback bool, err error) {
	if depth >= layoutMaxNestingDepth {
		return false, false, errors.New("exceeded max depth")
	}
	s.pos++ // '{'
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == '}' {
		s.pos++
		return false, false, nil
	}
	valDepth := depth + 1
	for {
		s.skipWS()
		kStart, kEnd, hasEscOrNonASCII, err := s.scanStringBytes()
		if err != nil {
			return false, false, err
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] != ':' {
			return false, false, fmt.Errorf("expected ':' at %d", s.pos)
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, io.ErrUnexpectedEOF
		}
		if hasEscOrNonASCII {
			fallback = true
			if err := s.skipValue(valDepth); err != nil {
				return false, false, err
			}
		} else {
			key := s.doc[kStart:kEnd]
			if len(key) == 5 && string(key) == "usage" {
				if s.consumeNull() {
					hasUsage = false
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return false, false, err
					}
					hasUsage = true
				}
			} else if len(key) == 5 && asciiEqualFold(key, "usage") {
				fallback = true
				if err := s.skipValue(valDepth); err != nil {
					return false, false, err
				}
			} else {
				if err := s.skipValue(valDepth); err != nil {
					return false, false, err
				}
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == '}' {
			s.pos++
			return hasUsage, fallback, nil
		}
		return false, false, fmt.Errorf("expected ',' or '}' at %d", s.pos)
	}
}

func (s *layoutScanner) scanContentPartsArray(depth int) (omitted int, fallback bool, err error) {
	if depth >= layoutMaxNestingDepth {
		return 0, false, errors.New("exceeded max depth")
	}
	s.pos++ // '['
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == ']' {
		s.pos++
		return 0, false, nil
	}
	elemDepth := depth + 1
	for {
		s.skipWS()
		if s.pos >= len(s.doc) {
			return 0, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == '{' {
			count, fb, err := s.scanContentPartObject(elemDepth)
			if err != nil {
				return 0, false, err
			}
			if fb {
				fallback = true
			}
			omitted += count
		} else {
			if err := s.skipValue(elemDepth); err != nil {
				return 0, false, err
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return 0, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == ']' {
			s.pos++
			return omitted, fallback, nil
		}
		return 0, false, fmt.Errorf("expected ',' or ']' at %d", s.pos)
	}
}

func (s *layoutScanner) scanContentPartObject(depth int) (omitted int, fallback bool, err error) {
	if depth >= layoutMaxNestingDepth {
		return 0, false, errors.New("exceeded max depth")
	}
	s.pos++ // '{'
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == '}' {
		s.pos++
		return 0, false, nil
	}
	var isImage, hasReason, partTypeErr bool
	valDepth := depth + 1
	for {
		s.skipWS()
		kStart, kEnd, hasEscOrNonASCII, err := s.scanStringBytes()
		if err != nil {
			return 0, false, err
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return 0, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] != ':' {
			return 0, false, fmt.Errorf("expected ':' at %d", s.pos)
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.doc) {
			return 0, false, io.ErrUnexpectedEOF
		}
		if hasEscOrNonASCII {
			fallback = true
			if err := s.skipValue(valDepth); err != nil {
				return 0, false, err
			}
		} else {
			key := s.doc[kStart:kEnd]
			switch len(key) {
			case 4:
				if string(key) == "type" {
					if s.consumeNull() {
						isImage = false
					} else if s.doc[s.pos] == '"' {
						vStart, vEnd, vEsc, err := s.scanStringBytes()
						if err != nil {
							return 0, false, err
						}
						if vEsc {
							fallback = true
						} else {
							isImage = string(s.doc[vStart:vEnd]) == string(schema.TurnPartTypeImage)
						}
					} else {
						if err := s.skipValue(valDepth); err != nil {
							return 0, false, err
						}
						partTypeErr = true
					}
				} else if asciiEqualFold(key, "type") {
					fallback = true
					if err := s.skipValue(valDepth); err != nil {
						return 0, false, err
					}
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return 0, false, err
					}
				}
			case 5:
				if string(key) == "image" {
					if s.consumeNull() {
						hasReason = false
					} else if s.doc[s.pos] == '{' {
						r, fb, imgErr, err := s.scanPartImageObject(valDepth)
						if err != nil {
							return 0, false, err
						}
						if fb {
							fallback = true
						}
						if imgErr {
							partTypeErr = true
						}
						hasReason = r
					} else {
						if err := s.skipValue(valDepth); err != nil {
							return 0, false, err
						}
						partTypeErr = true
					}
				} else if asciiEqualFold(key, "image") {
					fallback = true
					if err := s.skipValue(valDepth); err != nil {
						return 0, false, err
					}
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return 0, false, err
					}
				}
			default:
				if err := s.skipValue(valDepth); err != nil {
					return 0, false, err
				}
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return 0, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == '}' {
			s.pos++
			if !partTypeErr && isImage && hasReason {
				return 1, fallback, nil
			}
			return 0, fallback, nil
		}
		return 0, false, fmt.Errorf("expected ',' or '}' at %d", s.pos)
	}
}

func (s *layoutScanner) scanPartImageObject(depth int) (hasReason bool, fallback bool, typeErr bool, err error) {
	if depth >= layoutMaxNestingDepth {
		return false, false, false, errors.New("exceeded max depth")
	}
	s.pos++ // '{'
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == '}' {
		s.pos++
		return false, false, false, nil
	}
	valDepth := depth + 1
	for {
		s.skipWS()
		kStart, kEnd, hasEscOrNonASCII, err := s.scanStringBytes()
		if err != nil {
			return false, false, false, err
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] != ':' {
			return false, false, false, fmt.Errorf("expected ':' at %d", s.pos)
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, false, io.ErrUnexpectedEOF
		}
		if hasEscOrNonASCII {
			fallback = true
			if err := s.skipValue(valDepth); err != nil {
				return false, false, false, err
			}
		} else {
			key := s.doc[kStart:kEnd]
			if len(key) == 13 && string(key) == "omittedReason" {
				if s.consumeNull() {
					hasReason = false
				} else if s.doc[s.pos] == '"' {
					rStart, rEnd, rEsc, err := s.scanStringBytes()
					if err != nil {
						return false, false, false, err
					}
					if rEsc {
						fallback = true
					} else {
						hasReason = rEnd > rStart
					}
				} else {
					if err := s.skipValue(valDepth); err != nil {
						return false, false, false, err
					}
					typeErr = true
				}
			} else if len(key) == 13 && asciiEqualFold(key, "omittedReason") {
				fallback = true
				if err := s.skipValue(valDepth); err != nil {
					return false, false, false, err
				}
			} else {
				if err := s.skipValue(valDepth); err != nil {
					return false, false, false, err
				}
			}
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return false, false, false, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == '}' {
			s.pos++
			return hasReason, fallback, typeErr, nil
		}
		return false, false, false, fmt.Errorf("expected ',' or '}' at %d", s.pos)
	}
}

func asciiEqualFold(b []byte, target string) bool {
	if len(b) != len(target) {
		return false
	}
	for i := range b {
		c1 := b[i]
		c2 := target[i]
		if c1 == c2 {
			continue
		}
		if c1 >= 'A' && c1 <= 'Z' {
			c1 += 'a' - 'A'
		}
		if c2 >= 'A' && c2 <= 'Z' {
			c2 += 'a' - 'A'
		}
		if c1 != c2 {
			return false
		}
	}
	return true
}

type skippedValue struct {
	bytes []byte
	span  byteSpan
}

// skip reads one whole value and reports where it lay. The value's own bytes
// are returned for the small members the scanner interprets; the large ones are
// dropped by the caller.
func (s *layoutScanner) skip(depth int) (skippedValue, error) {
	s.skipWS()
	start := s.pos
	if err := s.skipValue(depth); err != nil {
		return skippedValue{}, err
	}
	return skippedValue{bytes: s.doc[start:s.pos], span: byteSpan{Start: int64(start), End: int64(s.pos)}}, nil
}

func (s *layoutScanner) skipWS() {
	for s.pos < len(s.doc) {
		switch s.doc[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

func (s *layoutScanner) consumeNull() bool {
	if s.pos+4 <= len(s.doc) &&
		s.doc[s.pos] == 'n' &&
		s.doc[s.pos+1] == 'u' &&
		s.doc[s.pos+2] == 'l' &&
		s.doc[s.pos+3] == 'l' {
		s.pos += 4
		return true
	}
	return false
}

func (s *layoutScanner) scanStringBytes() (start, end int, hasEscOrNonASCII bool, err error) {
	if s.pos >= len(s.doc) {
		return 0, 0, false, io.ErrUnexpectedEOF
	}
	if s.doc[s.pos] != '"' {
		return 0, 0, false, fmt.Errorf("expected '\"' at %d", s.pos)
	}
	s.pos++
	start = s.pos
	for s.pos < len(s.doc) {
		b := s.doc[s.pos]
		if b == '"' {
			end = s.pos
			s.pos++
			return start, end, hasEscOrNonASCII, nil
		}
		if b == '\\' {
			hasEscOrNonASCII = true
			s.pos++
			if s.pos >= len(s.doc) {
				return 0, 0, false, io.ErrUnexpectedEOF
			}
			switch s.doc[s.pos] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				s.pos++
			case 'u':
				s.pos++
				if s.pos+4 > len(s.doc) {
					return 0, 0, false, io.ErrUnexpectedEOF
				}
				for i := range 4 {
					if !isHexDigit(s.doc[s.pos+i]) {
						return 0, 0, false, fmt.Errorf("invalid unicode escape at %d", s.pos)
					}
				}
				s.pos += 4
			default:
				return 0, 0, false, fmt.Errorf("invalid escape at %d", s.pos)
			}
			continue
		}
		if b < 0x20 {
			return 0, 0, false, fmt.Errorf("control character in string at %d", s.pos)
		}
		if b >= 0x80 {
			hasEscOrNonASCII = true
		}
		s.pos++
	}
	return 0, 0, false, io.ErrUnexpectedEOF
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func (s *layoutScanner) skipValue(depth int) error {
	if s.pos >= len(s.doc) {
		return io.ErrUnexpectedEOF
	}
	switch s.doc[s.pos] {
	case '"':
		_, _, _, err := s.scanStringBytes()
		return err
	case '{':
		if depth >= layoutMaxNestingDepth {
			return errors.New("exceeded max depth")
		}
		s.pos++
		s.skipWS()
		if s.pos < len(s.doc) && s.doc[s.pos] == '}' {
			s.pos++
			return nil
		}
		for {
			s.skipWS()
			if _, _, _, err := s.scanStringBytes(); err != nil {
				return err
			}
			s.skipWS()
			if s.pos >= len(s.doc) {
				return io.ErrUnexpectedEOF
			}
			if s.doc[s.pos] != ':' {
				return fmt.Errorf("expected ':' at %d", s.pos)
			}
			s.pos++
			s.skipWS()
			if err := s.skipValue(depth + 1); err != nil {
				return err
			}
			s.skipWS()
			if s.pos >= len(s.doc) {
				return io.ErrUnexpectedEOF
			}
			if s.doc[s.pos] == ',' {
				s.pos++
				continue
			}
			if s.doc[s.pos] == '}' {
				s.pos++
				return nil
			}
			return fmt.Errorf("expected ',' or '}' at %d", s.pos)
		}
	case '[':
		if depth >= layoutMaxNestingDepth {
			return errors.New("exceeded max depth")
		}
		s.pos++
		s.skipWS()
		if s.pos < len(s.doc) && s.doc[s.pos] == ']' {
			s.pos++
			return nil
		}
		for {
			s.skipWS()
			if err := s.skipValue(depth + 1); err != nil {
				return err
			}
			s.skipWS()
			if s.pos >= len(s.doc) {
				return io.ErrUnexpectedEOF
			}
			if s.doc[s.pos] == ',' {
				s.pos++
				continue
			}
			if s.doc[s.pos] == ']' {
				s.pos++
				return nil
			}
			return fmt.Errorf("expected ',' or ']' at %d", s.pos)
		}
	case 't':
		if s.pos+4 <= len(s.doc) && s.doc[s.pos+1] == 'r' && s.doc[s.pos+2] == 'u' && s.doc[s.pos+3] == 'e' {
			s.pos += 4
			return nil
		}
		return fmt.Errorf("invalid literal at %d", s.pos)
	case 'f':
		if s.pos+5 <= len(s.doc) && s.doc[s.pos+1] == 'a' && s.doc[s.pos+2] == 'l' && s.doc[s.pos+3] == 's' && s.doc[s.pos+4] == 'e' {
			s.pos += 5
			return nil
		}
		return fmt.Errorf("invalid literal at %d", s.pos)
	case 'n':
		if s.consumeNull() {
			return nil
		}
		return fmt.Errorf("invalid literal at %d", s.pos)
	default:
		return s.skipNumber()
	}
}

func (s *layoutScanner) skipNumber() error {
	if s.pos >= len(s.doc) {
		return io.ErrUnexpectedEOF
	}
	if s.doc[s.pos] == '-' {
		s.pos++
		if s.pos >= len(s.doc) {
			return io.ErrUnexpectedEOF
		}
	}
	if s.doc[s.pos] == '0' {
		s.pos++
	} else if s.doc[s.pos] >= '1' && s.doc[s.pos] <= '9' {
		s.pos++
		for s.pos < len(s.doc) && s.doc[s.pos] >= '0' && s.doc[s.pos] <= '9' {
			s.pos++
		}
	} else {
		return fmt.Errorf("invalid number at %d", s.pos)
	}
	if s.pos < len(s.doc) && s.doc[s.pos] == '.' {
		s.pos++
		if s.pos >= len(s.doc) || s.doc[s.pos] < '0' || s.doc[s.pos] > '9' {
			return fmt.Errorf("invalid number fraction at %d", s.pos)
		}
		for s.pos < len(s.doc) && s.doc[s.pos] >= '0' && s.doc[s.pos] <= '9' {
			s.pos++
		}
	}
	if s.pos < len(s.doc) && (s.doc[s.pos] == 'e' || s.doc[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.doc) && (s.doc[s.pos] == '+' || s.doc[s.pos] == '-') {
			s.pos++
		}
		if s.pos >= len(s.doc) || s.doc[s.pos] < '0' || s.doc[s.pos] > '9' {
			return fmt.Errorf("invalid number exponent at %d", s.pos)
		}
		for s.pos < len(s.doc) && s.doc[s.pos] >= '0' && s.doc[s.pos] <= '9' {
			s.pos++
		}
	}
	return nil
}

func (s *layoutScanner) open(delim byte) (int64, error) {
	s.skipWS()
	if s.pos >= len(s.doc) {
		return 0, io.ErrUnexpectedEOF
	}
	if s.doc[s.pos] != delim {
		return 0, fmt.Errorf("expected %q", rune(delim))
	}
	start := int64(s.pos)
	s.pos++
	return start, nil
}

// members walks one object's members; fn consumes each member's value.
func (s *layoutScanner) members(depth int, fn func(key string) error) error {
	_, err := s.object(depth, fn)
	return err
}

func (s *layoutScanner) object(depth int, fn func(key string) error) (byteSpan, error) {
	if depth >= layoutMaxNestingDepth {
		return byteSpan{}, errors.New("exceeded max depth")
	}
	start, err := s.open('{')
	if err != nil {
		return byteSpan{}, fmt.Errorf("an object is required: %w", err)
	}
	s.skipWS()
	if s.pos < len(s.doc) && s.doc[s.pos] == '}' {
		s.pos++
		return byteSpan{Start: start, End: int64(s.pos)}, nil
	}
	for {
		s.skipWS()
		kStart, kEnd, hasEscOrNonASCII, err := s.scanStringBytes()
		if err != nil {
			return byteSpan{}, err
		}
		var key string
		if hasEscOrNonASCII {
			if err := json.Unmarshal(s.doc[kStart-1:kEnd+1], &key); err != nil {
				return byteSpan{}, err
			}
		} else {
			key = string(s.doc[kStart:kEnd])
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return byteSpan{}, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] != ':' {
			return byteSpan{}, fmt.Errorf("expected ':' at %d", s.pos)
		}
		s.pos++
		if err := fn(key); err != nil {
			return byteSpan{}, err
		}
		s.skipWS()
		if s.pos >= len(s.doc) {
			return byteSpan{}, io.ErrUnexpectedEOF
		}
		if s.doc[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.doc[s.pos] == '}' {
			s.pos++
			return byteSpan{Start: start, End: int64(s.pos)}, nil
		}
		return byteSpan{}, fmt.Errorf("expected ',' or '}' at %d", s.pos)
	}
}

// openTranscriptContent reads the generation row currently stores through the
// existing encrypted read and builds its content source. The read is
// readEncryptedTranscript: it authenticates the object against the row's
// identity, validates the content boundary, and reloads once when the object
// moved, asking authorize about the fresh row. Nothing is written: a stored
// shape that the whole-document read would rewrite is normalized in memory and
// left as stored.
func (h *Handler) openTranscriptContent(ctx context.Context, row sqlc.Transcript, authorize func(sqlc.Transcript) bool) (*openedTranscript, error) {
	read, err := h.readEncryptedTranscript(ctx, row, "", authorize)
	if err != nil {
		return nil, err
	}
	canonical, rewrite, err := canonicalContentBytesWithRewrite(ctx, read.Plaintext)
	if err != nil {
		return nil, err
	}
	hash := read.Identity.Hash()
	var durable bool
	if loaded, err := identityFromTranscript(read.Row); err == nil {
		if _, known := loaded.Known(); known {
			durable = true
		}
	}
	validation := schema.TranscriptReadServedLegacy
	if read.Strict {
		validation = schema.TranscriptReadPublishedStrict
	}
	if rewrite {
		validation = schema.TranscriptReadMigrated
	}
	id := schema.VillageUUID(uuidFromPg(read.Row.ID).String())
	index, err := newTranscriptIndex(transcriptIndexInput{
		Revision:      contentGeneration(read.Row.ContentRevision),
		ContentHash:   hash,
		Durable:       durable,
		ModelProvider: read.Row.ModelProvider,
		Bytes:         canonical,
		Validation:    validation,
		Transport:     schema.TranscriptReadTransport{Kind: schema.TranscriptReadTransportVillageTranscript, TranscriptID: &id},
	})
	if err != nil {
		return nil, err
	}
	return &openedTranscript{Index: index, Bytes: index, Reloaded: read.Reloaded, SourceRow: read.Row}, nil
}

// canonicalContentBytes is the whole-document read's normalization without its
// write: the bytes GET /content would serve for this stored object, before the
// per-viewer repository withholding. A stored object that is already canonical
// is returned as it is. Anything older is migrated and re-encoded, falling back
// as the whole-document read falls back, but never persisted: installing a
// rewritten generation stays the whole-document read's decision.
func canonicalContentBytes(ctx context.Context, raw []byte) ([]byte, error) {
	result, _, err := canonicalContentBytesWithRewrite(ctx, raw)
	return result, err
}

func canonicalContentBytesWithRewrite(ctx context.Context, raw []byte) ([]byte, bool, error) {
	payload, rewrite, err := defaultContentMigrator.Migrate(ctx, raw)
	if err != nil {
		return nil, false, err
	}
	if err := validateObservedModelValues(payload); err != nil {
		return nil, false, err
	}
	if err := validateThinkingLevelValues(payload); err != nil {
		return nil, false, err
	}
	if !rewrite {
		return raw, false, nil
	}
	encoded, encodeErr := encodeCanonicalTranscript(payload)
	switch {
	case encodeErr == nil:
		return encoded, true, nil
	case errors.Is(encodeErr, errCanonicalRewriteTooLarge):
		result, err := originalContentEnvelope(raw)
		return result, true, err
	default:
		if payload.RetainedUnknown != nil || payload.Diagnostics != nil {
			return nil, false, errors.New("Stored retained transcript failed canonical validation during read normalization in handler.canonicalContentBytes; no content was indexed; republish valid canonical content and retry")
		}
		result, err := marshalTranscriptContentEnvelope(currentContractVersion, payload)
		return result, true, err
	}
}
