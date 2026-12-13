package work

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRequeue(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	tMock := nowEpochSeconds() - 10
	setNowEpochSecondsMock(tMock)
	defer resetNowEpochSecondsMock()

	enqueuer := NewEnqueuer(ns, pool)
	_, err := enqueuer.EnqueueIn("wat", -9, nil)
	assert.NoError(t, err)
	_, err = enqueuer.EnqueueIn("wat", -9, nil)
	assert.NoError(t, err)
	_, err = enqueuer.EnqueueIn("foo", 10, nil)
	assert.NoError(t, err)
	_, err = enqueuer.EnqueueIn("foo", 14, nil)
	assert.NoError(t, err)
	_, err = enqueuer.EnqueueIn("bar", 19, nil)
	assert.NoError(t, err)

	resetNowEpochSecondsMock()

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"wat", "foo", "bar"})
	re.start()
	re.drain()
	re.stop()

	assert.EqualValues(t, 2, listSize(pool, redisKeyJobs(ns, "wat")))
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobs(ns, "bar")))
	assert.EqualValues(t, 2, zsetSize(pool, redisKeyScheduled(ns)))

	j := jobOnQueue(pool, redisKeyJobs(ns, "foo"))
	assert.Equal(t, j.Name, "foo")

	// Because we mocked time to 10 seconds ago above, the job was put on the zset with t=10 secs ago
	// We want to ensure it's requeued with t=now.
	// On boundary conditions with the VM, nowEpochSeconds() might be 1 or 2 secs ahead of EnqueuedAt
	assert.True(t, (j.EnqueuedAt+2) >= nowEpochSeconds())

}

func TestRequeueUnknown(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	tMock := nowEpochSeconds() - 10
	setNowEpochSecondsMock(tMock)
	defer resetNowEpochSecondsMock()

	enqueuer := NewEnqueuer(ns, pool)
	_, err := enqueuer.EnqueueIn("wat", -9, nil)
	assert.NoError(t, err)

	nowish := nowEpochSeconds()
	setNowEpochSecondsMock(nowish)

	// Requeuer that does NOT know about "wat" should skip it,
	// leaving it in the scheduled set for another requeuer.
	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"bar"})
	re.start()
	re.drain()
	re.stop()

	assert.EqualValues(t, 1, zsetSize(pool, redisKeyScheduled(ns)))
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyDead(ns)))
}

// A due job that no pool here knows must not hold back the due jobs behind it.
func TestRequeueSkipsPastUnknownJob(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	tMock := nowEpochSeconds() - 10
	setNowEpochSecondsMock(tMock)
	defer resetNowEpochSecondsMock()

	enqueuer := NewEnqueuer(ns, pool)
	// "typo" is due first, so it sits at the head of the scheduled set.
	_, err := enqueuer.EnqueueIn("typo", -9, nil)
	assert.NoError(t, err)
	_, err = enqueuer.EnqueueIn("bar", -5, nil)
	assert.NoError(t, err)
	_, err = enqueuer.EnqueueIn("bar", -4, Q{"n": 2})
	assert.NoError(t, err)

	setNowEpochSecondsMock(nowEpochSeconds())

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"bar"})
	re.start()
	re.drain()
	re.stop()

	assert.EqualValues(t, 2, listSize(pool, redisKeyJobs(ns, "bar")))
	assert.EqualValues(t, 1, zsetSize(pool, redisKeyScheduled(ns)), "the unknown job stays for a pool that knows it")
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyDead(ns)))
}

// More due jobs of other pools than one batch holds must not hide a job this
// pool handles, and must stay where they are for the pool that owns them.
func TestRequeuePagesPastManyUnknownJobs(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	const unknown = 3*requeueScanBatch + 50
	conn := pool.Get()
	defer conn.Close()
	for i := 0; i < unknown; i++ {
		conn.Send("ZADD", redisKeyScheduled(ns), now-1000, fmt.Sprintf(`{"name":"other","id":"o%d","t":1,"args":{}}`, i))
	}
	conn.Send("ZADD", redisKeyScheduled(ns), now-10, `{"name":"foo","id":"mine","t":1,"args":{}}`)
	conn.Send("ZADD", redisKeyScheduled(ns), now+1000, `{"name":"foo","id":"later","t":1,"args":{}}`)
	_, err := conn.Do("")
	assert.NoError(t, err)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})
	re.start()
	re.drain()
	re.stop()

	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.Equal(t, "mine", jobOnQueue(pool, redisKeyJobs(ns, "foo")).ID)
	assert.EqualValues(t, unknown+1, zsetSize(pool, redisKeyScheduled(ns)))
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyDead(ns)))
}

// Beyond the per-call scan limit the requeuer keeps its place between calls,
// so a known job is reached however many foreign jobs are due before it.
func TestRequeueReachesKnownJobBeyondScanLimit(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	const unknown = 2*requeueScanLimit + 50
	conn := pool.Get()
	defer conn.Close()
	for i := 0; i < unknown; i++ {
		conn.Send("ZADD", redisKeyScheduled(ns), now-1000, fmt.Sprintf(`{"name":"other","id":"o%d","t":1,"args":{}}`, i))
	}
	conn.Send("ZADD", redisKeyScheduled(ns), now-10, `{"name":"foo","id":"mine","t":1,"args":{}}`)
	_, err := conn.Do("")
	assert.NoError(t, err)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})

	// Each call inspects a bounded number of entries, reports how far it got
	// and yields.
	assert.Equal(t, requeueMore, re.process())
	assert.Equal(t, requeueScanLimit, re.scanOffset)
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.Equal(t, requeueMore, re.process())
	assert.Equal(t, 2*requeueScanLimit, re.scanOffset)

	// The third call reaches the known job and the end of the set, after
	// which scanning starts from the front again.
	assert.Equal(t, requeueDone, re.process())
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.Equal(t, 0, re.scanOffset)
	assert.EqualValues(t, unknown, zsetSize(pool, redisKeyScheduled(ns)))
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyDead(ns)))
}

// Draining does not stop at the scan limit.
func TestRequeueDrainContinuesPastScanLimit(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	const unknown = 2*requeueScanLimit + 50
	conn := pool.Get()
	defer conn.Close()
	for i := 0; i < unknown; i++ {
		conn.Send("ZADD", redisKeyScheduled(ns), now-1000, fmt.Sprintf(`{"name":"other","id":"o%d","t":1,"args":{}}`, i))
	}
	conn.Send("ZADD", redisKeyScheduled(ns), now-10, `{"name":"foo","id":"mine","t":1,"args":{}}`)
	_, err := conn.Do("")
	assert.NoError(t, err)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})
	re.start()
	re.drain()
	re.stop()

	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, unknown, zsetSize(pool, redisKeyScheduled(ns)))
}
