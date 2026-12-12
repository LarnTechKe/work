package work

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxJobNameLength is the longest job name, in bytes, ValidateJobName accepts.
	MaxJobNameLength = 200

	// MaxJobArgsDepth is how deeply the arguments of a job may nest, counting
	// the arguments map itself as the first level. Redis decodes jobs with a
	// JSON parser that refuses documents nested deeper than 1000 levels.
	MaxJobArgsDepth = 64

	// MaxJobPayloadBytes is the largest encoded job (name, ID, arguments and
	// options together) the Enqueuer accepts.
	MaxJobPayloadBytes = 1 << 20

	// MaxJobRetries is the largest per-job RetryOptions.MaxRetries. Larger
	// values are lowered to it.
	MaxJobRetries int64 = 10000

	// MaxRetryBaseDelay is the largest per-job RetryOptions.BaseDelay, in
	// seconds (one year). Larger values are lowered to it.
	MaxRetryBaseDelay int64 = 365 * 24 * 60 * 60

	// UndecodableJobName is the name of the dead-set entry that replaces a
	// queue or schedule entry no job could be decoded from. It contains a
	// space, so it is never the name of a real job.
	UndecodableJobName = "undecodable job"
)

// ErrInvalidJobName is wrapped by the errors ValidateJobName returns.
var ErrInvalidJobName = errors.New("work: invalid job name")

// ErrJobTooLarge is wrapped by the error the Enqueuer returns for a job whose
// encoded form exceeds MaxJobPayloadBytes.
var ErrJobTooLarge = errors.New("work: job too large")

// ErrJobArgsTooDeep is wrapped by the error the Enqueuer returns for a job
// whose arguments nest deeper than MaxJobArgsDepth.
var ErrJobArgsTooDeep = errors.New("work: job arguments nested too deeply")

// reservedJobNameSuffixes are the suffixes the library appends to a queue's
// key to form its control keys; see the constants in redis.go.
var reservedJobNameSuffixes = []string{
	redisSuffixInProgress,
	redisSuffixPaused,
	redisSuffixLock,
	redisSuffixLockInfo,
	redisSuffixMaxConcurrency,
}

// reservedJobNames are names whose per-job keys would be keys the library
// uses for something else.
var reservedJobNames = []string{
	redisHistoryIndexName, // "<namespace>:history:index" is the history index
}

// ValidateJobName reports whether name can be used as a job name. Job names
// become part of Redis keys and of the comma-separated list a worker pool
// publishes in its heartbeat, so a name is rejected when it:
//
//   - is empty, longer than MaxJobNameLength bytes, or not valid UTF-8
//   - contains whitespace, a control character or a comma
//   - ends in a suffix of a queue's control keys (":paused", ":lock",
//     ":lock_info", ":max_concurrency", ":inprogress")
//   - is "index", whose history key is the history index
//
// Colons, hyphens, dots and other punctuation are allowed, so namespaced names
// such as "billing:send-invoice" are valid.
//
// The Enqueuer, the periodic schedule functions of Client and job registration
// on a WorkerPool all apply it.
func ValidateJobName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: the name is empty", ErrInvalidJobName)
	}
	if len(name) > MaxJobNameLength {
		return fmt.Errorf("%w: the name is %d bytes long, the limit is %d", ErrInvalidJobName, len(name), MaxJobNameLength)
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w %q: not valid UTF-8", ErrInvalidJobName, name)
	}
	for _, r := range name {
		switch {
		case r == ',':
			return fmt.Errorf("%w %q: contains a comma", ErrInvalidJobName, name)
		case unicode.IsSpace(r):
			return fmt.Errorf("%w %q: contains whitespace", ErrInvalidJobName, name)
		case unicode.IsControl(r):
			return fmt.Errorf("%w %q: contains a control character", ErrInvalidJobName, name)
		}
	}
	for _, suffix := range reservedJobNameSuffixes {
		if strings.HasSuffix(name, suffix) {
			return fmt.Errorf("%w %q: ends in the reserved suffix %q", ErrInvalidJobName, name, suffix)
		}
	}
	for _, reserved := range reservedJobNames {
		if name == reserved {
			return fmt.Errorf("%w %q: the name is reserved", ErrInvalidJobName, name)
		}
	}
	return nil
}

// checkJobPayload rejects an encoded job that is too large or whose arguments
// nest too deeply.
func checkJobPayload(rawJSON []byte) error {
	if len(rawJSON) > MaxJobPayloadBytes {
		return fmt.Errorf("%w: %d bytes encoded, the limit is %d", ErrJobTooLarge, len(rawJSON), MaxJobPayloadBytes)
	}
	// The job object is one level above its arguments.
	if jsonDepthExceeds(rawJSON, MaxJobArgsDepth+1) {
		return fmt.Errorf("%w: the limit is %d levels", ErrJobArgsTooDeep, MaxJobArgsDepth)
	}
	return nil
}

// jsonDepthExceeds reports whether the arrays and objects of a JSON document
// nest deeper than max.
func jsonDepthExceeds(doc []byte, max int) bool {
	depth := 0
	inString := false
	for i := 0; i < len(doc); i++ {
		c := doc[i]
		if inString {
			switch c {
			case '\\':
				i++ // skip the escaped character
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > max {
				return true
			}
		case '}', ']':
			depth--
		}
	}
	return false
}

// serializeChecked encodes a job that is about to be stored, refusing an
// invalid name and an oversized or too deeply nested payload.
func (j *Job) serializeChecked() ([]byte, error) {
	if err := ValidateJobName(j.Name); err != nil {
		return nil, err
	}
	rawJSON, err := j.serialize()
	if err != nil {
		return nil, err
	}
	if err := checkJobPayload(rawJSON); err != nil {
		return nil, err
	}
	return rawJSON, nil
}

// An undecodable entry of at most undecodableRawCap bytes is kept whole, hex
// encoded, in its dead-set record; of a larger one only the first
// undecodablePrefixBytes bytes are kept.
const (
	undecodableRawCap         = 64 << 10
	undecodableRawCapLua      = "65536"
	undecodablePrefixBytes    = 256
	undecodablePrefixBytesLua = "256"
)

// UndecodableJobRaw returns the original bytes of the entry that a dead job
// named UndecodableJobName stands for, so that it can be repaired and
// enqueued again. ok is false when job is not such a record, or when the
// entry was larger than 64 KiB and only its size, SHA-1 and prefix were kept.
func UndecodableJobRaw(job *Job) (raw []byte, ok bool) {
	if job == nil || job.Name != UndecodableJobName {
		return nil, false
	}
	encoded, isString := job.Args["raw_hex"].(string)
	if !isString {
		return nil, false
	}
	raw, err := hex.DecodeString(encoded)
	if err != nil {
		return nil, false
	}
	return raw, true
}

// undecodableID is the ID an entry is known by when no job can be decoded
// from it: the SHA-1 of its bytes, as Redis' redis.sha1hex computes it.
func undecodableID(raw []byte) string {
	sum := sha1.Sum(raw)
	return hex.EncodeToString(sum[:])
}

// undecodableJob builds the dead-set record that stands in for an entry no job
// can be decoded from. queue is the job name of the queue it was taken from,
// when known. Keep in sync with redisLuaUndecodableRecord.
func undecodableJob(raw []byte, reason string, queue string, now int64) *Job {
	id := undecodableID(raw)
	if len(reason) > 200 {
		reason = reason[:200]
	}
	args := map[string]interface{}{
		"undecodable": true,
		"raw_size":    len(raw),
		"raw_sha1":    id,
	}
	if len(raw) <= undecodableRawCap {
		args["raw_hex"] = hex.EncodeToString(raw)
	} else {
		args["raw_prefix_hex"] = hex.EncodeToString(raw[:undecodablePrefixBytes])
	}
	if queue != "" {
		args["queue"] = queue
	}
	return &Job{
		Name:       UndecodableJobName,
		ID:         id,
		EnqueuedAt: now,
		Args:       args,
		Fails:      1,
		LastErr:    "undecodable job: " + reason,
		FailedAt:   now,
	}
}
