package backfill

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/contentstate"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/scanner"
	"github.com/peasant-labs/village/backend/internal/storage"
)

// TranscriptReader is the one thing the private key count may do with object
// storage. It has no way to write or delete.
type TranscriptReader interface {
	ReadBounded(context.Context, uuid.UUID, storage.BlobDescriptor, storage.LoadedContentIdentity, int64) ([]byte, storage.ContentIdentity, error)
}

// PrivateKeyUnread says why a transcript was not checked.
type PrivateKeyUnread uint8

const (
	// PrivateKeyNotReached: the run ended before it came to the transcript.
	PrivateKeyNotReached PrivateKeyUnread = iota
	// PrivateKeyContentUnavailable: the row says that its content is lost.
	PrivateKeyContentUnavailable
	// PrivateKeyTooLarge: over the limit on memory for one transcript.
	PrivateKeyTooLarge
	// PrivateKeyObjectMissing: object storage has no object under the key.
	PrivateKeyObjectMissing
	// PrivateKeyStorageFailed: object storage did not return the object, twice.
	PrivateKeyStorageFailed
	// PrivateKeyDamaged: the object does not authenticate.
	PrivateKeyDamaged
	// PrivateKeyNoDataKey: the row or the keyring gives no key to decrypt with.
	PrivateKeyNoDataKey
	privateKeyUnreadReasons
)

func (r PrivateKeyUnread) String() string {
	return [privateKeyUnreadReasons]string{"not_reached", "content_unavailable", "too_large", "object_missing", "storage_failed", "damaged", "no_data_key"}[r]
}

const (
	// DefaultPrivateKeyCountPause is the shortest pause between two transcripts.
	// After a slow read the pause is as long as the read, up to a limit, so the
	// count takes at most half of what one reader could.
	DefaultPrivateKeyCountPause = 100 * time.Millisecond
	maximumPrivateKeyCountPause = 10 * time.Second

	// privateKeyCountContentLimit is the largest content the server accepts.
	privateKeyCountContentLimit int64 = 128 << 20
	privateKeyCountReadTimeout        = 5 * time.Minute
	privateKeyCountProgress           = 15 * time.Second
	// privateKeyCountListings bounds how often the list is read again to catch
	// what was published while the count ran.
	privateKeyCountListings = 5
	// privateKeyCountStorageFailures in a row mean that storage is down.
	privateKeyCountStorageFailures = 10
	// privateKeyCountReturnMemory is the size from which the memory of a
	// transcript is given back at once.
	privateKeyCountReturnMemory = 8 << 20
	privateKeyCountGCPercent    = 20
)

// PrivateKeyCount is the outcome of one run. It holds numbers only.
type PrivateKeyCount struct {
	// Transcripts is how many the last list held, and nil when there is none.
	Transcripts *int
	Checked     int
	Unread      [privateKeyUnreadReasons]int
	// WithKeyText counts the checked transcripts that hold key text, by
	// visibility.
	WithKeyText map[string]int
	// Owners is how many accounts own a transcript with key text.
	Owners int
}

// Complete reports whether every transcript was checked.
func (c PrivateKeyCount) Complete() bool {
	return c.Transcripts != nil && c.Checked == *c.Transcripts
}

// PrivateKeyCounter counts the transcripts whose current content holds text of a
// private key. It writes nothing, and its log lines hold numbers only.
type PrivateKeyCounter struct {
	Pool   *pgxpool.Pool
	Blobs  TranscriptReader
	Logger *slog.Logger
	Pause  time.Duration
	// contentLimit replaces privateKeyCountContentLimit in tests.
	contentLimit int64
}

// privateKeyRecord is what the count remembers of one transcript, for the
// object it had at that time.
type privateKeyRecord struct {
	object  string
	checked bool
	keyText bool
	unread  PrivateKeyUnread
	tries   int
}

// Run reads one transcript at a time. A transcript that is published, replaced
// or deleted meanwhile is caught by a new list at the end, and visibility and
// owner are counted as that last list has them. The result counts what was done
// even when there is an error.
func (c PrivateKeyCounter) Run(ctx context.Context) (PrivateKeyCount, error) {
	const incomplete = "the private key count is not complete; nothing was changed"
	if c.contentLimit == 0 {
		c.contentLimit = privateKeyCountContentLimit
	}
	// Reading one transcript of the largest size then takes about 320 MB instead
	// of 460: the count shares its memory with the site.
	defer debug.SetGCPercent(debug.SetGCPercent(privateKeyCountGCPercent))
	records := map[pgtype.UUID]*privateKeyRecord{}
	var rows []sqlc.ListTranscriptsForPrivateKeyCountRow
	var bytesRead int64
	started, reported, failures := time.Now(), time.Now(), 0
	for listing := 0; ; listing++ {
		var listed []sqlc.ListTranscriptsForPrivateKeyCountRow
		err := c.query(ctx, func(q *sqlc.Queries) (err error) {
			listed, err = q.ListTranscriptsForPrivateKeyCount(ctx)
			return err
		})
		if err != nil {
			return countPrivateKeys(rows, records), fmt.Errorf("%s: the list of transcripts could not be read; restore the database and run it again: %w", incomplete, err)
		}
		rows = listed // not nil, also when there is no transcript
		var open []sqlc.ListTranscriptsForPrivateKeyCountRow
		for _, row := range rows {
			if needsPrivateKeyRead(row, records[row.ID]) {
				open = append(open, row)
			}
		}
		if len(open) == 0 || listing == privateKeyCountListings {
			break
		}
		for done, row := range open {
			begun := time.Now()
			record, size, err := c.read(ctx, row.ID)
			if ctx.Err() != nil {
				return countPrivateKeys(rows, records), fmt.Errorf("%s: it was stopped; run it again from the start: %w", incomplete, ctx.Err())
			}
			if errors.Is(err, pgx.ErrNoRows) {
				continue // deleted since the list
			}
			if err != nil {
				return countPrivateKeys(rows, records), fmt.Errorf("%s: a row could not be read; restore the database and run it again: %w", incomplete, err)
			}
			if before := records[row.ID]; before != nil && before.object == record.object {
				record.tries += before.tries
			}
			records[row.ID] = &record
			bytesRead += size
			if record.checked || record.unread != PrivateKeyStorageFailed {
				failures = 0
			} else if failures++; failures == privateKeyCountStorageFailures {
				return countPrivateKeys(rows, records), fmt.Errorf("%s: object storage failed %d times in a row; restore it and run the count again", incomplete, failures)
			}
			if size >= privateKeyCountReturnMemory {
				debug.FreeOSMemory()
			}
			if time.Since(reported) >= privateKeyCountProgress {
				reported = time.Now()
				c.Logger.Info("private_key_count_progress", append([]any{
					"round", listing + 1, "done", done + 1, "of", len(open),
					"megabytes", bytesRead >> 20, "seconds", int(time.Since(started).Seconds()),
				}, countPrivateKeys(rows, records).LogAttrs()...)...)
			}
			select {
			case <-ctx.Done():
			case <-time.After(min(max(time.Since(begun), c.Pause), maximumPrivateKeyCountPause)):
			}
		}
	}
	result := countPrivateKeys(rows, records)
	if !result.Complete() {
		return result, fmt.Errorf("%s: %d of %d transcripts were not checked; the counts by reason say why", incomplete, *result.Transcripts-result.Checked, *result.Transcripts)
	}
	return result, nil
}

// query runs one query in a transaction that PostgreSQL refuses writes in. A
// setting of the connection would do less: behind a pooler, the next query can
// run on another one.
func (c PrivateKeyCounter) query(ctx context.Context, run func(*sqlc.Queries) error) error {
	return pgx.BeginTxFunc(ctx, c.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return run(sqlc.New(tx))
	})
}

func needsPrivateKeyRead(row sqlc.ListTranscriptsForPrivateKeyCountRow, record *privateKeyRecord) bool {
	if row.ContentState == string(contentstate.Unavailable) {
		return false
	}
	if record == nil || record.object != row.BlobKey {
		return true
	}
	return !record.checked && record.unread == PrivateKeyStorageFailed && record.tries < 2
}

// read checks the current content of one transcript. An error is one of the
// database; everything else is in the record.
func (c PrivateKeyCounter) read(ctx context.Context, id pgtype.UUID) (privateKeyRecord, int64, error) {
	var row sqlc.GetTranscriptDescriptorForPrivateKeyCountRow
	err := c.query(ctx, func(q *sqlc.Queries) (err error) {
		row, err = q.GetTranscriptDescriptorForPrivateKeyCount(ctx, id)
		return err
	})
	if err != nil {
		return privateKeyRecord{}, 0, err
	}
	unread := func(reason PrivateKeyUnread) (privateKeyRecord, int64, error) {
		return privateKeyRecord{object: row.BlobKey, unread: reason, tries: 1}, 0, nil
	}
	if row.BlobSizeBytes.Valid && row.BlobSizeBytes.Int64 > c.contentLimit {
		return unread(PrivateKeyTooLarge)
	}
	descriptor, err := storage.NewBlobDescriptor(storage.ObjectKey(row.BlobKey), row.WrappedDataKey, storage.EncryptionAlgorithm(row.EncryptionAlgorithm), storage.KeyVersion(row.KeyVersion))
	if err != nil {
		return unread(PrivateKeyNoDataKey)
	}
	// The object authenticates against the transcript by itself. Its recorded
	// hash is not needed, and some old rows have none.
	identity, err := storage.NewLoadedContentIdentity(nil, nil)
	if err != nil {
		return unread(PrivateKeyNoDataKey)
	}
	readCtx, cancel := context.WithTimeout(ctx, privateKeyCountReadTimeout)
	defer cancel()
	content, _, err := c.Blobs.ReadBounded(readCtx, uuid.UUID(id.Bytes), descriptor, identity, c.contentLimit+storage.CiphertextOverheadBytes)
	var missing *types.NoSuchKey
	switch {
	case err == nil:
		return privateKeyRecord{object: row.BlobKey, checked: true, keyText: scanner.HasPrivateKeyText(content), tries: 1}, int64(len(content)), nil
	case errors.As(err, &missing):
		return unread(PrivateKeyObjectMissing)
	case errors.Is(err, storage.ErrObjectLookupUncertain):
		return unread(PrivateKeyStorageFailed)
	case errors.Is(err, storage.ErrObjectIntegrityUncertain):
		return unread(PrivateKeyDamaged)
	default:
		return unread(PrivateKeyNoDataKey)
	}
}

// countPrivateKeys counts the rows of the last list by what is known of the
// object each of them has.
func countPrivateKeys(rows []sqlc.ListTranscriptsForPrivateKeyCountRow, records map[pgtype.UUID]*privateKeyRecord) PrivateKeyCount {
	result := PrivateKeyCount{WithKeyText: map[string]int{}}
	if rows == nil {
		return result
	}
	transcripts := len(rows)
	result.Transcripts = &transcripts
	owners := map[pgtype.UUID]bool{}
	for _, row := range rows {
		record := records[row.ID]
		switch {
		case row.ContentState == string(contentstate.Unavailable):
			result.Unread[PrivateKeyContentUnavailable]++
		case record == nil || record.object != row.BlobKey:
			result.Unread[PrivateKeyNotReached]++
		case !record.checked:
			result.Unread[record.unread]++
		default:
			result.Checked++
			if record.keyText {
				result.WithKeyText[row.Visibility]++
				owners[row.OwnerID] = true
			}
		}
	}
	result.Owners = len(owners)
	return result
}

// LogAttrs returns the numbers for a log line. Without a list there are none,
// so that a failed run never reads as a count of zero.
func (c PrivateKeyCount) LogAttrs() []any {
	if c.Transcripts == nil {
		return nil
	}
	attrs := []any{"transcripts", *c.Transcripts, "checked", c.Checked, "not_checked", *c.Transcripts - c.Checked}
	for reason, count := range c.Unread {
		if count > 0 {
			attrs = append(attrs, "not_checked_"+PrivateKeyUnread(reason).String(), count)
		}
	}
	return append(attrs,
		"note", "may include example keys",
		"with_key_text_public", c.WithKeyText["public"],
		"with_key_text_shared", c.WithKeyText["shared"],
		"with_key_text_private", c.WithKeyText["private"],
		"owners_with_key_text", c.Owners)
}
