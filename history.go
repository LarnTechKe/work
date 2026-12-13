package work

import (
	"encoding/json"
	"fmt"

	"github.com/gomodule/redigo/redis"
)

// History is bounded three ways: entries older than 15 days are removed, the
// number of entries is capped, and large arguments are not copied into it.
// The limits are variables so that an application can change them before it
// starts its worker pools.
var (
	// MaxHistoryEntries caps the namespace's history log. When there are
	// more, the oldest are removed.
	MaxHistoryEntries int64 = 200000

	// MaxHistoryEntriesPerJob caps each job name's own history log.
	MaxHistoryEntriesPerJob int64 = 50000

	// MaxHistoryArgsBytes is the largest encoded size of a job's arguments
	// that is copied into history as it is. Above it, each large argument is
	// replaced by a note of its size. The job itself is never changed.
	MaxHistoryArgsBytes = 8 * 1024
)

// historyArgValueBytes is how large one argument may be and still be kept
// when a job's arguments are too large for history as a whole.
const historyArgValueBytes = 256

// historyTrimBatch is how many entries one trim script call removes, and
// historyTrimMaxBatches how many calls one cleaning pass makes at most.
const (
	historyTrimBatch      = 500
	historyTrimMaxBatches = 1000
)

// historyArgs returns the arguments to record in history for a job: the
// arguments themselves when they are small, otherwise a copy that keeps every
// key and replaces each large value with a note of its size. Keeping the keys
// lets a reader still see the shape of the job.
func historyArgs(args map[string]interface{}) map[string]interface{} {
	if len(args) == 0 {
		return args
	}
	encoded, err := json.Marshal(args)
	if err != nil || len(encoded) <= MaxHistoryArgsBytes {
		return args
	}

	trimmed := make(map[string]interface{}, len(args))
	for key, value := range args {
		raw, err := json.Marshal(value)
		if err == nil && len(raw) <= historyArgValueBytes {
			trimmed[key] = value
			continue
		}
		trimmed[key] = fmt.Sprintf("[not kept in history: %d bytes]", len(raw))
	}
	if again, err := json.Marshal(trimmed); err == nil && len(again) <= MaxHistoryArgsBytes {
		return trimmed
	}
	// Too many keys to keep even as notes.
	return map[string]interface{}{
		"_history": fmt.Sprintf("[arguments not kept in history: %d bytes]", len(encoded)),
	}
}

// KEYS[1] = history zset, eg work:history
// KEYS[2] = history index hash, eg work:history:index
// ARGV[1] = most entries to keep
// ARGV[2] = most entries to remove in this call
// Removes the oldest entries above the cap. An entry's index record goes with
// it only when the index still points at that same entry: a job that was
// retried has several entries and the index holds the latest.
// Returns: number of entries removed
var redisLuaTrimHistoryCmd = `
local excess = redis.call('zcard', KEYS[1]) - tonumber(ARGV[1])
if excess <= 0 then
  return 0
end
local batch = tonumber(ARGV[2])
if excess > batch then
  excess = batch
end
local old = redis.call('zrange', KEYS[1], 0, excess - 1)
for i = 1, #old do
  local ok, j = pcall(cjson.decode, old[i])
  if ok and type(j) == 'table' and type(j['id']) == 'string' then
    if redis.call('hget', KEYS[2], j['id']) == old[i] then
      redis.call('hdel', KEYS[2], j['id'])
    end
  end
end
redis.call('zremrangebyrank', KEYS[1], 0, excess - 1)
return excess
`

// trimHistory removes the oldest entries above the caps from the namespace's
// history log, its index, and each of the given job names' own logs.
func trimHistory(conn redis.Conn, namespace string, jobNames []string) error {
	if MaxHistoryEntries > 0 {
		script := redis.NewScript(2, redisLuaTrimHistoryCmd)
		for i := 0; i < historyTrimMaxBatches; i++ {
			removed, err := redis.Int64(script.Do(conn, redisKeyHistory(namespace), redisKeyHistoryIndex(namespace), MaxHistoryEntries, historyTrimBatch))
			if err != nil {
				return err
			}
			if removed < historyTrimBatch {
				break
			}
		}
	}
	if MaxHistoryEntriesPerJob > 0 {
		for _, jobName := range jobNames {
			if _, err := conn.Do("ZREMRANGEBYRANK", redisKeyHistoryByName(namespace, jobName), 0, -(MaxHistoryEntriesPerJob + 1)); err != nil {
				return err
			}
		}
	}
	return nil
}
