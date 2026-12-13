package work

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
)

func TestHistoryArgsKeepsSmallArguments(t *testing.T) {
	args := map[string]interface{}{"body": `{"id":1}`, "n": 3}
	assert.Equal(t, args, historyArgs(args))
	assert.Nil(t, historyArgs(nil))
}

func TestHistoryArgsLeavesOutLargeValuesButKeepsKeys(t *testing.T) {
	big := strings.Repeat("x", MaxHistoryArgsBytes*2)
	args := map[string]interface{}{"body": big, "tenant": "acme"}

	got := historyArgs(args)
	assert.Equal(t, "acme", got["tenant"])
	note, isString := got["body"].(string)
	assert.True(t, isString, "a string argument stays a string")
	assert.Contains(t, note, "not kept in history")
	assert.Equal(t, big, args["body"], "the job's own arguments are untouched")

	encoded, err := json.Marshal(got)
	assert.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), MaxHistoryArgsBytes)
}

func TestHistoryArgsWithTooManyKeys(t *testing.T) {
	args := map[string]interface{}{}
	for i := 0; i < 2000; i++ {
		args[fmt.Sprintf("key-%d", i)] = strings.Repeat("y", 300)
	}
	got := historyArgs(args)
	assert.Len(t, got, 1)
	encoded, _ := json.Marshal(got)
	assert.LessOrEqual(t, len(encoded), MaxHistoryArgsBytes)
}

// A job with large arguments runs with them, and history records it without.
func TestWorkerRecordsLargeJobInHistoryWithoutItsArguments(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	big := strings.Repeat("z", MaxHistoryArgsBytes*4)
	var seen int
	wp := NewWorkerPool(TestContext{}, 1, ns, pool)
	wp.Job("big", func(job *Job) error {
		seen = len(job.ArgString("body"))
		return nil
	})
	enqueuer := NewEnqueuer(ns, pool)
	job, err := enqueuer.Enqueue("big", Q{"body": big})
	assert.NoError(t, err)
	wp.Start()
	wp.Drain()
	wp.Stop()
	assert.Equal(t, len(big), seen)

	client := NewClient(ns, pool)
	recorded, err := client.HistoryJobByID(job.ID)
	assert.NoError(t, err)
	if assert.NotNil(t, recorded) {
		assert.Equal(t, "success", recorded.Status)
		assert.Contains(t, recorded.ArgString("body"), "not kept in history")
	}

	conn := pool.Get()
	defer conn.Close()
	members, err := redis.ByteSlices(conn.Do("ZRANGE", redisKeyHistory(ns), 0, -1))
	assert.NoError(t, err)
	if assert.Len(t, members, 1) {
		assert.Less(t, len(members[0]), MaxHistoryArgsBytes)
	}
}

func TestCleanHistoryTrimsToTheCaps(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	oldAll, oldPerJob := MaxHistoryEntries, MaxHistoryEntriesPerJob
	MaxHistoryEntries, MaxHistoryEntriesPerJob = 1200, 700
	defer func() { MaxHistoryEntries, MaxHistoryEntriesPerJob = oldAll, oldPerJob }()

	conn := pool.Get()
	defer conn.Close()
	now := nowEpochSeconds()
	assert.NoError(t, conn.Send("SADD", redisKeyKnownJobs(ns), "a", "b"))
	entry := func(i int, id string) []byte {
		name := "a"
		if i%2 == 1 {
			name = "b"
		}
		raw, _ := json.Marshal(&HistoryJob{CompletedAt: now - 3000 + int64(i), Status: "success", Job: &Job{Name: name, ID: id, EnqueuedAt: now}})
		return raw
	}
	// 3000 entries, oldest first. The job "retried" has an old entry and a
	// recent one, and the index holds the recent one.
	for i := 0; i < 3000; i++ {
		id := fmt.Sprintf("job-%d", i)
		if i == 10 || i == 2990 {
			id = "retried"
		}
		raw := entry(i, id)
		score := now - 3000 + int64(i)
		conn.Send("ZADD", redisKeyHistory(ns), score, raw)
		conn.Send("ZADD", redisKeyHistoryByName(ns, map[bool]string{true: "a", false: "b"}[i%2 == 0]), score, raw)
		conn.Send("HSET", redisKeyHistoryIndex(ns), id, raw)
	}
	assert.NoError(t, conn.Flush())
	for i := 0; i < 3001; i++ {
		_, err := conn.Receive()
		assert.NoError(t, err)
	}

	reaper := newDeadPoolReaper(ns, pool, nil)
	assert.NoError(t, reaper.cleanHistoryConn(conn))

	count := func(cmd, key string) int64 {
		n, err := redis.Int64(conn.Do(cmd, key))
		assert.NoError(t, err)
		return n
	}
	assert.EqualValues(t, 1200, count("ZCARD", redisKeyHistory(ns)))
	assert.EqualValues(t, 700, count("ZCARD", redisKeyHistoryByName(ns, "a")))
	assert.EqualValues(t, 700, count("ZCARD", redisKeyHistoryByName(ns, "b")))
	// 1800 entries went; 1799 index records went with them, and the one for
	// "retried" stayed because it points at the entry that was kept.
	assert.EqualValues(t, 1200, count("HLEN", redisKeyHistoryIndex(ns)))

	client := NewClient(ns, pool)
	gone, err := client.HistoryJobByID("job-5")
	assert.NoError(t, err)
	assert.Nil(t, gone)
	kept, err := client.HistoryJobByID("job-2999")
	assert.NoError(t, err)
	assert.NotNil(t, kept)
	retried, err := client.HistoryJobByID("retried")
	assert.NoError(t, err)
	if assert.NotNil(t, retried) {
		assert.EqualValues(t, now-3000+2990, retried.CompletedAt)
	}

	// The newest entries are the ones kept.
	scores, err := redis.Strings(conn.Do("ZRANGE", redisKeyHistory(ns), 0, 0, "WITHSCORES"))
	assert.NoError(t, err)
	if assert.Len(t, scores, 2) {
		assert.Equal(t, fmt.Sprint(now-3000+1800), scores[1])
	}

	// A second pass has nothing left to do.
	assert.NoError(t, reaper.cleanHistoryConn(conn))
	assert.EqualValues(t, 1200, count("ZCARD", redisKeyHistory(ns)))
}
