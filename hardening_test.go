package work

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A cron expression that parses but matches no date: the 30th of February.
const neverFiringSpec = "0 0 30 2 *"

// within fails the test if fn has not returned after d.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", what, d)
	}
}

func nestedArgs(depth int) map[string]interface{} {
	var v interface{} = "leaf"
	for i := 1; i < depth; i++ {
		v = []interface{}{v}
	}
	return map[string]interface{}{"a": v}
}

func redisDo(t *testing.T, pool *redis.Pool, cmd string, args ...interface{}) interface{} {
	t.Helper()
	conn := pool.Get()
	defer conn.Close()
	v, err := conn.Do(cmd, args...)
	require.NoError(t, err)
	return v
}

// --- cron expressions that never fire ---

func TestPeriodicTicksEndsForSpecThatNeverFires(t *testing.T) {
	// Parsed directly: ParsePeriodicSpec refuses this expression.
	schedule, err := periodicSpecParser.Parse(neverFiringSpec)
	require.NoError(t, err)

	now := time.Unix(1468359453, 0)
	within(t, 5*time.Second, "periodicTicks", func() {
		assert.Empty(t, periodicTicks(schedule, now, now.Add(periodicEnqueuerHorizon)))
	})
}

func TestParsePeriodicSpecRejectsSpecThatNeverFires(t *testing.T) {
	_, err := ParsePeriodicSpec(neverFiringSpec)
	assert.Error(t, err)

	_, err = ParsePeriodicSpec("0 0 29 2 *") // leap years only, but it does fire
	assert.NoError(t, err)
}

func TestPeriodicEnqueuerSkipsSpecThatNeverFires(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	setNowEpochSecondsMock(1468359453)
	defer resetNowEpochSecondsMock()

	// A schedule stored before such expressions were refused, next to a good one.
	redisDo(t, pool, "HSET", redisKeyPeriodicSchedules(ns), "never",
		`{"name":"never","job_name":"never_job","spec":"`+neverFiringSpec+`","enabled":true}`)
	redisDo(t, pool, "HSET", redisKeyPeriodicSchedules(ns), "minutely",
		`{"name":"minutely","job_name":"minutely_job","spec":"* * * * *","enabled":true}`)

	// And a code-defined job with the same expression.
	schedule, err := periodicSpecParser.Parse(neverFiringSpec)
	require.NoError(t, err)
	pjs := []*periodicJob{{jobName: "never_code_job", spec: neverFiringSpec, schedule: schedule}}

	pe := newPeriodicEnqueuer(ns, pool, pjs)
	within(t, 10*time.Second, "periodicEnqueuer.enqueue", func() {
		assert.NoError(t, pe.enqueue())
	})

	// Only the good schedule produced jobs, and the pass completed.
	assert.EqualValues(t, 4, zsetSize(pool, redisKeyScheduled(ns)))
	raws, err := redis.Strings(redisDo(t, pool, "ZRANGE", redisKeyScheduled(ns), 0, -1), nil)
	require.NoError(t, err)
	for _, raw := range raws {
		assert.Contains(t, raw, `"name":"minutely_job"`)
	}
	assert.EqualValues(t, 1468359453, getInt64(pool, redisKeyLastPeriodicEnqueue(ns)))
}

func TestPeriodicSchedulesRejectSpecThatNeverFires(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	client := NewClient(ns, pool)
	s := &PeriodicSchedule{Name: "never", JobName: "foo", Spec: neverFiringSpec, Enabled: true}

	within(t, 10*time.Second, "SeedPeriodicSchedule", func() {
		seeded, err := client.SeedPeriodicSchedule(s)
		assert.Error(t, err)
		assert.Zero(t, seeded)
	})
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyScheduled(ns)))

	assert.Error(t, client.AddPeriodicSchedule(s))
	stored, err := client.PeriodicSchedule("never")
	assert.NoError(t, err)
	assert.Nil(t, stored)
}

func TestWorkerPoolPeriodicallyEnqueueRejectsSpecThatNeverFires(t *testing.T) {
	pool := newTestPool(":6379")
	wp := NewWorkerPool(TestContext{}, 1, "work", pool)
	assert.Panics(t, func() { wp.PeriodicallyEnqueue(neverFiringSpec, "foo") })
}

// --- undecodable entries ---

func TestRequeueMovesUndecodableEntriesToDead(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	tooDeep := `{"name":"foo","id":"deep","t":1,"args":{"a":` + strings.Repeat("[", 1001) + strings.Repeat("]", 1001) + `}}`
	bad := []string{
		"not json \x00\xff\"}",
		tooDeep,
		`"a string"`,
		`{"id":"no-name","t":1,"args":{}}`,
	}
	for i, raw := range bad {
		redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-100+int64(i), raw)
	}
	redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-10, `{"name":"foo","id":"good","t":1,"args":{}}`)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})
	re.start()
	re.drain()
	re.stop()

	// The job behind the undecodable entries was requeued.
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyScheduled(ns)))
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.Equal(t, "good", jobOnQueue(pool, redisKeyJobs(ns, "foo")).ID)

	// Each undecodable entry became a readable record in the dead set.
	client := NewClient(ns, pool)
	dead, count, err := client.DeadJobs(1)
	require.NoError(t, err)
	require.EqualValues(t, len(bad), count)
	ids := map[string]bool{}
	for _, d := range dead {
		ids[d.ID] = true
		assert.Equal(t, UndecodableJobName, d.Name)
		assert.Contains(t, d.LastErr, "undecodable job")
		assert.Equal(t, true, d.Args["undecodable"])
		assert.Equal(t, d.ID, d.Args["raw_sha1"])
		// The original entry can be recovered from the record.
		raw, ok := UndecodableJobRaw(d.Job)
		assert.True(t, ok)
		assert.Equal(t, d.ID, undecodableID(raw))
	}
	for _, raw := range bad {
		assert.True(t, ids[undecodableID([]byte(raw))], "no record for %.20q", raw)
	}

	// Retrying such a record does not put it on a queue, and it can be deleted.
	assert.NoError(t, client.RetryAllDeadJobs())
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobs(ns, UndecodableJobName)))
	dead, count, err = client.DeadJobs(1)
	require.NoError(t, err)
	require.EqualValues(t, len(bad), count)
	for _, d := range dead {
		// Still whole after the trip through the retry script.
		raw, ok := UndecodableJobRaw(d.Job)
		assert.True(t, ok)
		assert.Equal(t, d.ID, undecodableID(raw))
		assert.Equal(t, ErrNotRetried, client.RetryDeadJob(d.DiedAt, d.ID))
	}
	dead, _, err = client.DeadJobs(1)
	require.NoError(t, err)
	require.Len(t, dead, len(bad))
	for _, d := range dead {
		raw, ok := UndecodableJobRaw(d.Job)
		assert.True(t, ok)
		assert.Equal(t, d.ID, undecodableID(raw))
		assert.NoError(t, client.DeleteDeadJob(d.DiedAt, d.ID))
	}
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyDead(ns)))
}

func TestClientListsAndDeletesUndecodableEntries(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	client := NewClient(ns, pool)
	garbage := "\xffnot json"
	// Decodable by Redis but not into a Job: Lua wrote the number in exponent form.
	exponent := `{"name":"foo","id":"exp","t":1,"args":{},"max_retries":1e+17}`

	for _, key := range []string{redisKeyDead(ns), redisKeyRetry(ns), redisKeyScheduled(ns)} {
		redisDo(t, pool, "ZADD", key, 1000, garbage)
		redisDo(t, pool, "ZADD", key, 1000, exponent)
		redisDo(t, pool, "ZADD", key, 1000, `{"name":"foo","id":"good","t":1,"args":{}}`)
	}

	dead, count, err := client.DeadJobs(1)
	require.NoError(t, err)
	assert.EqualValues(t, 3, count)
	require.Len(t, dead, 3)
	retry, _, err := client.RetryJobs(1)
	require.NoError(t, err)
	require.Len(t, retry, 3)
	scheduled, _, err := client.ScheduledJobs(1)
	require.NoError(t, err)
	require.Len(t, scheduled, 3)

	// Retrying one job is not stopped by its unreadable neighbours.
	redisDo(t, pool, "SADD", redisKeyKnownJobs(ns), "foo")
	assert.NoError(t, client.RetryDeadJob(1000, "good"))
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.Equal(t, ErrNotRetried, client.RetryDeadJob(1000, undecodableID([]byte(garbage))))

	// Every unreadable entry is listed under an ID that deletes it.
	for _, d := range dead {
		if d.ID != "good" {
			assert.Equal(t, UndecodableJobName, d.Name)
			assert.NoError(t, client.DeleteDeadJob(d.DiedAt, d.ID))
		}
	}
	for _, r := range retry {
		assert.NoError(t, client.DeleteRetryJob(r.RetryAt, r.ID))
	}
	for _, s := range scheduled {
		assert.NoError(t, client.DeleteScheduledJob(s.RunAt, s.ID))
	}
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyDead(ns)))
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyRetry(ns)))
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyScheduled(ns)))
}

func TestClientRetryAllDeadJobsSkipsUndecodableEntries(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	redisDo(t, pool, "SADD", redisKeyKnownJobs(ns), "foo")
	redisDo(t, pool, "ZADD", redisKeyDead(ns), 1000, "\xffnot json")
	redisDo(t, pool, "ZADD", redisKeyDead(ns), 1001, `{"name":"foo","id":"good","t":1,"args":{},"fails":3,"err":"x"}`)

	assert.NoError(t, NewClient(ns, pool).RetryAllDeadJobs())
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, 1, zsetSize(pool, redisKeyDead(ns)))
}

func TestEnqueueRejectsOversizedAndDeeplyNestedArgs(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)
	enqueuer := NewEnqueuer(ns, pool)

	_, err := enqueuer.Enqueue("foo", nestedArgs(MaxJobArgsDepth))
	assert.NoError(t, err)

	tooDeep := nestedArgs(MaxJobArgsDepth + 1)
	tooBig := Q{"a": strings.Repeat("x", MaxJobPayloadBytes)}
	// Brackets inside strings are text, not structure.
	_, err = enqueuer.Enqueue("foo", Q{"a": strings.Repeat("[{\\\"", 500)})
	assert.NoError(t, err)
	assert.EqualValues(t, 2, listSize(pool, redisKeyJobs(ns, "foo")))

	for name, args := range map[string]map[string]interface{}{"deep": tooDeep, "big": tooBig} {
		want := ErrJobArgsTooDeep
		if name == "big" {
			want = ErrJobTooLarge
		}
		_, err = enqueuer.Enqueue("foo", args)
		assert.True(t, errors.Is(err, want), "%s Enqueue: %v", name, err)
		_, err = enqueuer.EnqueueIn("foo", 10, args)
		assert.True(t, errors.Is(err, want), "%s EnqueueIn: %v", name, err)
		_, err = enqueuer.EnqueueUnique("foo", args)
		assert.True(t, errors.Is(err, want), "%s EnqueueUnique: %v", name, err)
		_, err = enqueuer.EnqueueUniqueIn("foo", 10, args)
		assert.True(t, errors.Is(err, want), "%s EnqueueUniqueIn: %v", name, err)
		_, err = enqueuer.EnqueueWithOptions("foo", args, EnqueueOptions{})
		assert.True(t, errors.Is(err, want), "%s EnqueueWithOptions: %v", name, err)
		_, err = enqueuer.EnqueueWithOptions("foo", args, EnqueueOptions{Delay: time.Minute})
		assert.True(t, errors.Is(err, want), "%s EnqueueWithOptions delayed: %v", name, err)
		_, err = enqueuer.EnqueueWithOptions("foo", args, EnqueueOptions{Unique: true})
		assert.True(t, errors.Is(err, want), "%s EnqueueWithOptions unique: %v", name, err)
	}
	assert.EqualValues(t, 2, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyScheduled(ns)))

	client := NewClient(ns, pool)
	err = client.AddPeriodicSchedule(&PeriodicSchedule{Name: "deep", JobName: "foo", Spec: "* * * * *", Args: tooDeep, Enabled: true})
	assert.True(t, errors.Is(err, ErrJobArgsTooDeep), "%v", err)
}

// --- job names ---

func TestValidateJobName(t *testing.T) {
	valid := []string{
		"foo",
		"send_email",
		"ph-pos-api:process_payout_schedules",
		"auth:create_business_account",
		"a.b/c-d_e:f",
		"paused",
		"lock",
		"foo:locked",
		"foo:inprogress:bar",
		"reindex",
		"index:rebuild",
		"emails:índice",
		strings.Repeat("n", MaxJobNameLength),
	}
	for _, name := range valid {
		assert.NoError(t, ValidateJobName(name), name)
	}

	invalid := []string{
		"",
		strings.Repeat("n", MaxJobNameLength+1),
		"foo bar",
		"foo\tbar",
		"foo\nbar",
		" foo",
		"foo bar",
		"foo\x00bar",
		"foo\x7f",
		"foo,bar",
		"foo\xff",
		"foo:paused",
		"foo:lock",
		"foo:lock_info",
		"foo:max_concurrency",
		"foo:inprogress",
		"foo:somepool:inprogress",
		"index",
	}
	for _, name := range invalid {
		err := ValidateJobName(name)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "%q: %v", name, err)
	}
}

// The suffix list must cover every key the library derives from a queue's key.
func TestReservedSuffixesCoverQueueControlKeys(t *testing.T) {
	queue := redisKeyJobs("ns", "foo")
	for _, key := range []string{
		redisKeyJobsInProgress("ns", "pool", "foo"),
		redisKeyJobsPaused("ns", "foo"),
		redisKeyJobsLock("ns", "foo"),
		redisKeyJobsLockInfo("ns", "foo"),
		redisKeyJobsConcurrency("ns", "foo"),
	} {
		name := "foo" + strings.TrimPrefix(key, queue)
		assert.Error(t, ValidateJobName(name), name)
	}
	assert.Error(t, ValidateJobName(strings.TrimPrefix(redisKeyHistoryIndex("ns"), redisKeyHistoryByName("ns", ""))))
}

func TestInvalidJobNamesAreRejectedEverywhere(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	enqueuer := NewEnqueuer(ns, pool)
	client := NewClient(ns, pool)

	for _, name := range []string{"foo:paused", "foo:lock", "a,b", "index", ""} {
		_, err := enqueuer.Enqueue(name, nil)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "Enqueue %q: %v", name, err)
		_, err = enqueuer.EnqueueIn(name, 10, nil)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "EnqueueIn %q: %v", name, err)
		_, err = enqueuer.EnqueueUnique(name, nil)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "EnqueueUnique %q: %v", name, err)
		_, err = enqueuer.EnqueueUniqueIn(name, 10, nil)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "EnqueueUniqueIn %q: %v", name, err)
		_, err = enqueuer.EnqueueUniqueByKey(name, nil, Q{"k": 1})
		assert.True(t, errors.Is(err, ErrInvalidJobName), "EnqueueUniqueByKey %q: %v", name, err)
		_, err = enqueuer.EnqueueUniqueInByKey(name, 10, nil, Q{"k": 1})
		assert.True(t, errors.Is(err, ErrInvalidJobName), "EnqueueUniqueInByKey %q: %v", name, err)
		for _, opts := range []EnqueueOptions{{}, {Delay: time.Minute}, {Unique: true}, {Unique: true, Delay: time.Minute}} {
			_, err = enqueuer.EnqueueWithOptions(name, nil, opts)
			assert.True(t, errors.Is(err, ErrInvalidJobName), "EnqueueWithOptions %q %+v: %v", name, opts, err)
		}

		s := &PeriodicSchedule{Name: "s", JobName: name, Spec: "* * * * *", Enabled: true}
		err = client.AddPeriodicSchedule(s)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "AddPeriodicSchedule %q: %v", name, err)
		_, err = client.SeedPeriodicSchedule(s)
		assert.True(t, errors.Is(err, ErrInvalidJobName), "SeedPeriodicSchedule %q: %v", name, err)

		wp := NewWorkerPool(TestContext{}, 1, ns, pool)
		assert.Panics(t, func() { wp.Job(name, func(*Job) error { return nil }) }, name)
		assert.Panics(t, func() { wp.AddKnownJobNames(name) }, name)
		assert.Panics(t, func() { wp.PeriodicallyEnqueue("* * * * *", name) }, name)
	}

	// Nothing was written: no queue, no control key of "foo", no schedule.
	keys, err := redis.Strings(redisDo(t, pool, "KEYS", ns+"*"), nil)
	require.NoError(t, err)
	assert.Empty(t, keys)

	// Names with colons and hyphens keep working.
	_, err = enqueuer.Enqueue("ph-pos-api:process_payout_schedules", nil)
	assert.NoError(t, err)
	wp := NewWorkerPool(TestContext{}, 1, ns, pool)
	assert.NotPanics(t, func() { wp.Job("auth:create_business_account", func(*Job) error { return nil }) })
}

func TestPeriodicEnqueuerSkipsStoredScheduleWithInvalidJobName(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	setNowEpochSecondsMock(1468359453)
	defer resetNowEpochSecondsMock()

	redisDo(t, pool, "HSET", redisKeyPeriodicSchedules(ns), "bad",
		`{"name":"bad","job_name":"foo:paused","spec":"* * * * *","enabled":true}`)

	pe := newPeriodicEnqueuer(ns, pool, nil)
	assert.NoError(t, pe.enqueue())
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyScheduled(ns)))
}

// --- retry options ---

func TestEnqueueWithOptionsClampsRetryOptions(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	enqueuer := NewEnqueuer(ns, pool)
	job, err := enqueuer.EnqueueWithOptions("foo", nil, EnqueueOptions{
		Retry: &RetryOptions{MaxRetries: 100000000000000000, BaseDelay: 100000000000000000, Strategy: BackoffLinear},
	})
	require.NoError(t, err)
	assert.Equal(t, MaxJobRetries, *job.MaxRetries)
	assert.Equal(t, MaxRetryBaseDelay, *job.BackoffBase)

	queued := jobOnQueue(pool, redisKeyJobs(ns, "foo"))
	assert.Equal(t, MaxJobRetries, *queued.MaxRetries)
	assert.Equal(t, MaxRetryBaseDelay, *queued.BackoffBase)

	// In-range values are kept as given.
	job, err = enqueuer.EnqueueWithOptions("foo", nil, EnqueueOptions{Retry: &RetryOptions{MaxRetries: 7, BaseDelay: 90}})
	require.NoError(t, err)
	assert.EqualValues(t, 7, *job.MaxRetries)
	assert.EqualValues(t, 90, *job.BackoffBase)
}

// A delayed job with clamped retry options survives the trip through the
// requeue script and is still readable by a worker.
func TestClampedRetryOptionsSurviveRequeue(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	setNowEpochSecondsMock(nowEpochSeconds() - 100)
	enqueuer := NewEnqueuer(ns, pool)
	_, err := enqueuer.EnqueueWithOptions("foo", nil, EnqueueOptions{
		Delay: time.Second,
		Retry: &RetryOptions{MaxRetries: math.MaxInt64, BaseDelay: math.MaxInt64, Strategy: BackoffFixed},
	})
	resetNowEpochSecondsMock()
	require.NoError(t, err)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})
	re.start()
	re.drain()
	re.stop()

	raw, err := redis.Bytes(redisDo(t, pool, "LINDEX", redisKeyJobs(ns, "foo"), 0), nil)
	require.NoError(t, err)
	job, err := newJob(raw, nil, nil)
	require.NoError(t, err, string(raw))
	assert.Equal(t, MaxJobRetries, *job.MaxRetries)
	assert.Equal(t, MaxRetryBaseDelay, *job.BackoffBase)
}

func TestWorkerDeadLettersUndecodableJobAndReleasesLock(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	jobTypes := map[string]*jobType{
		"foo": {Name: "foo", JobOptions: JobOptions{Priority: 1, MaxConcurrency: 1}, IsGeneric: true, GenericHandler: func(*Job) error { return nil }},
	}
	redisDo(t, pool, "SET", redisKeyJobsConcurrency(ns, "foo"), 1)

	// What the requeue script makes of max_retries = 1e17.
	poison := `{"name":"foo","id":"poison","t":1,"args":{},"max_retries":1e+17}`
	redisDo(t, pool, "LPUSH", redisKeyJobs(ns, "foo"), poison)
	redisDo(t, pool, "LPUSH", redisKeyJobs(ns, "foo"), `{"name":"foo","id":"good","t":1,"args":{}}`)

	w := newWorker(ns, "1", pool, tstCtxType, nil, jobTypes, nil)

	job, err := w.fetchJob()
	assert.Nil(t, job)
	assert.Error(t, err)

	// The entry is gone from in-progress and the concurrency slot is free again.
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobsInProgress(ns, "1", "foo")))
	assert.EqualValues(t, 0, getInt64(pool, redisKeyJobsLock(ns, "foo")))
	assert.EqualValues(t, 0, hgetInt64(pool, redisKeyJobsLockInfo(ns, "foo"), "1"))

	// It is in the dead set as a readable, deletable record.
	client := NewClient(ns, pool)
	dead, count, err := client.DeadJobs(1)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	assert.Equal(t, UndecodableJobName, dead[0].Name)
	assert.Equal(t, undecodableID([]byte(poison)), dead[0].ID)
	assert.Equal(t, "foo", dead[0].Args["queue"])
	raw, ok := UndecodableJobRaw(dead[0].Job)
	assert.True(t, ok)
	assert.Equal(t, poison, string(raw))
	assert.Equal(t, true, dead[0].Args["undecodable"])
	assert.NoError(t, client.DeleteDeadJob(dead[0].DiedAt, dead[0].ID))

	// With a limit of one job in flight, the next job can still be fetched.
	job, err = w.fetchJob()
	require.NoError(t, err)
	require.NotNil(t, job)
	assert.Equal(t, "good", job.ID)
}

func TestBackoffNeverOverflows(t *testing.T) {
	huge := int64(math.MaxInt64)
	hugeType := int(BackoffLinear)
	fixedType := int(BackoffFixed)
	expType := int(BackoffExponential)
	negative := &jobType{JobOptions: JobOptions{Backoff: func(*Job) int64 { return -5 }}}
	overflowing := &jobType{JobOptions: JobOptions{Backoff: func(*Job) int64 { return math.MaxInt64 }}}

	cases := []struct {
		jt  *jobType
		job *Job
	}{
		{nil, &Job{Fails: huge}},
		{nil, &Job{Fails: 60000}}, // 60000^4 overflows int64
		{nil, &Job{Fails: 100000000000000000}},
		{nil, &Job{Fails: 3, BackoffType: &hugeType, BackoffBase: &huge}},
		{nil, &Job{Fails: huge, BackoffType: &hugeType, BackoffBase: &huge}},
		{nil, &Job{Fails: 1, BackoffType: &fixedType, BackoffBase: &huge}},
		{nil, &Job{Fails: huge, BackoffType: &expType}},
		{negative, &Job{Fails: 1}},
		{overflowing, &Job{Fails: 1}},
	}
	now := time.Now().Unix()
	for i, c := range cases {
		for n := 0; n < 50; n++ { // the default backoff has random jitter
			backoff := calcJobBackoff(c.jt, c.job)
			assert.GreaterOrEqual(t, backoff, int64(0), "case %d", i)
			assert.LessOrEqual(t, backoff, maxBackoffSeconds, "case %d", i)
			assert.GreaterOrEqual(t, now+backoff, now, "case %d", i)
		}
	}

	// Ordinary values are untouched.
	base := int64(30)
	assert.EqualValues(t, 90, calcJobBackoff(nil, &Job{Fails: 3, BackoffType: &hugeType, BackoffBase: &base}))
	assert.EqualValues(t, 30, calcJobBackoff(nil, &Job{Fails: 3, BackoffType: &fixedType, BackoffBase: &base}))
}

// --- Client.Queues ---

func TestClientQueuesToleratesUndecodableOldestJob(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	enqueuer := NewEnqueuer(ns, pool)
	_, err := enqueuer.Enqueue("foo", nil)
	require.NoError(t, err)
	redisDo(t, pool, "RPUSH", redisKeyJobs(ns, "foo"), "not json")

	var queues []*Queue
	assert.NotPanics(t, func() {
		queues, err = NewClient(ns, pool).Queues()
	})
	require.NoError(t, err)
	require.Len(t, queues, 1)
	assert.Equal(t, "foo", queues[0].JobName)
	assert.EqualValues(t, 2, queues[0].Count)
	assert.EqualValues(t, 0, queues[0].Latency)
}

// --- unique_key ---

func TestWorkerIgnoresForeignUniqueKey(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	w := newWorker(ns, "1", pool, tstCtxType, nil, map[string]*jobType{}, nil)

	foreign := []string{
		ns + ":known_jobs_copy",               // same namespace, not a unique-job key
		ns + ":unique:other:{}",               // another job's unique key
		"othernamespace:unique:foo:{\"a\":1}", // another namespace
	}
	for _, key := range foreign {
		redisDo(t, pool, "SET", key, `{"name":"foo","id":"swapped","t":1,"args":{"swapped":true}}`)
		defer redisDo(t, pool, "DEL", key)

		job := &Job{Name: "foo", ID: "j", Unique: true, UniqueKey: key}
		assert.Nil(t, w.getAndDeleteUniqueJob(job), key)
		exists, err := redis.Int(redisDo(t, pool, "EXISTS", key), nil)
		require.NoError(t, err)
		assert.Equal(t, 1, exists, "%s was deleted", key)
	}

	// A real unique key of this job is still read and deleted.
	key, err := redisKeyUniqueJob(ns, "foo", Q{"a": 1})
	require.NoError(t, err)
	redisDo(t, pool, "SET", key, `{"name":"foo","id":"updated","t":1,"args":{"a":2}}`)
	updated := w.getAndDeleteUniqueJob(&Job{Name: "foo", ID: "j", Unique: true, UniqueKey: key})
	require.NotNil(t, updated)
	assert.Equal(t, "updated", updated.ID)
	exists, err := redis.Int(redisDo(t, pool, "EXISTS", key), nil)
	require.NoError(t, err)
	assert.Equal(t, 0, exists)
}

// The retry-all script of earlier versions of this library, which may still
// run against the same Redis from a dashboard or client that was not upgraded.
const previousLuaRequeueAllDeadCmd = `
local jobs, i, j, queue, found, requeuedCount
jobs = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[2], 'LIMIT', 0, ARGV[3])
local jobCount = #jobs
requeuedCount = 0
for i=1,jobCount do
  j = cjson.decode(jobs[i])
  redis.call('zrem', KEYS[1], jobs[i])
  queue = ARGV[1] .. j['name']
  found = false
  for _,v in pairs(KEYS) do
    if v == queue then
      j['t'] = tonumber(ARGV[2])
      j['fails'] = nil
      j['failed_at'] = nil
      j['err'] = nil
      redis.call('lpush', queue, cjson.encode(j))
      requeuedCount = requeuedCount + 1
      found = true
      break
    end
  end
  if not found then
    j['err'] = 'unknown job when requeueing'
    j['failed_at'] = tonumber(ARGV[2])
    redis.call('zadd', KEYS[1], ARGV[2] + 5, cjson.encode(j))
  end
end
return requeuedCount
`

func TestUndecodableRecordKeepsRawEntry(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	small := "\x00\xff not json, \"quoted\" \\ and \n control bytes"
	atCap := strings.Repeat("x", undecodableRawCap)
	overCap := strings.Repeat("y", undecodableRawCap+1)
	for i, raw := range []string{small, atCap, overCap} {
		redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-100+int64(i), raw)
	}

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})
	re.start()
	re.drain()
	re.stop()
	require.EqualValues(t, 3, zsetSize(pool, redisKeyDead(ns)))

	check := func() {
		t.Helper()
		dead, _, err := NewClient(ns, pool).DeadJobs(1)
		require.NoError(t, err)
		require.Len(t, dead, 3)
		recovered := map[string]bool{}
		for _, d := range dead {
			assert.Equal(t, UndecodableJobName, d.Name)
			raw, ok := UndecodableJobRaw(d.Job)
			if !ok {
				// Too large to keep: size, SHA-1 and a prefix remain.
				assert.Equal(t, undecodableID([]byte(overCap)), d.ID)
				assert.EqualValues(t, len(overCap), d.Args["raw_size"])
				assert.Equal(t, strings.Repeat("79", undecodablePrefixBytes), d.Args["raw_prefix_hex"])
				continue
			}
			recovered[string(raw)] = true
		}
		assert.True(t, recovered[small], "small entry not recovered")
		assert.True(t, recovered[atCap], "entry at the cap not recovered")
		assert.Len(t, recovered, 2)
	}
	check()

	// The records survive the previous version's retry-all script as well.
	_, err := redis.NewScript(1, previousLuaRequeueAllDeadCmd).Do(pool.Get(), redisKeyDead(ns), redisKeyJobsPrefix(ns), now+10, 1000)
	require.NoError(t, err)
	require.EqualValues(t, 3, zsetSize(pool, redisKeyDead(ns)))
	check()

	// The same record is built on the Go side, for entries a worker fetches.
	for _, raw := range []string{small, atCap, overCap} {
		job := undecodableJob([]byte(raw), "reason", "foo", now)
		got, ok := UndecodableJobRaw(job)
		assert.Equal(t, len(raw) <= undecodableRawCap, ok)
		if ok {
			assert.Equal(t, raw, string(got))
		}
	}
	_, ok := UndecodableJobRaw(&Job{Name: "foo", Args: Q{"raw_hex": "00"}})
	assert.False(t, ok)
}

// --- requeue scan budget ---

func TestRequeueScanIsBoundedByBytes(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	// Twenty foreign jobs of 300 KB each: three times the byte budget.
	const foreign = 20
	padding := strings.Repeat("p", 300<<10)
	for i := 0; i < foreign; i++ {
		redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-1000+int64(i),
			fmt.Sprintf(`{"name":"other","id":"o%d","t":1,"args":{"p":"%s"}}`, i, padding))
	}
	redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-10, `{"name":"foo","id":"mine","t":1,"args":{}}`)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})

	// One call stops when it has inspected requeueScanBytes and reports how
	// far it got; the next resumes there.
	calls := 0
	offsets := []int{}
	for {
		status := re.process()
		calls++
		if status == requeueDone {
			break
		}
		require.Equal(t, requeueMore, status)
		offsets = append(offsets, re.scanOffset)
		require.Less(t, calls, 50)
	}
	perCall := requeueScanBytes / len(padding)
	require.NotEmpty(t, offsets)
	assert.Equal(t, perCall, offsets[0])
	for i := 1; i < len(offsets); i++ {
		assert.Equal(t, perCall, offsets[i]-offsets[i-1])
	}
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, foreign, zsetSize(pool, redisKeyScheduled(ns)))
	assert.Equal(t, 0, re.scanOffset)
}

// An entry larger than the whole byte budget is still stepped over.
func TestRequeueScanPassesEntryLargerThanBudget(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-1000,
		`{"name":"other","id":"huge","t":1,"args":{"p":"`+strings.Repeat("p", requeueScanBytes+1)+`"}}`)
	redisDo(t, pool, "ZADD", redisKeyScheduled(ns), now-10, `{"name":"foo","id":"mine","t":1,"args":{}}`)

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})
	re.start()
	re.drain()
	re.stop()

	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, 1, zsetSize(pool, redisKeyScheduled(ns)))
}

// Known jobs behind a foreign backlog are moved many per call, and the
// backlog is not decoded again for each of them.
func TestRequeueMovesManyKnownJobsPerCall(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	now := nowEpochSeconds()
	const foreign = requeueScanLimit - 1
	const known = 3000
	conn := pool.Get()
	defer conn.Close()
	for i := 0; i < foreign; i++ {
		conn.Send("ZADD", redisKeyScheduled(ns), now-5000, fmt.Sprintf(`{"name":"other","id":"o%d","t":1,"args":{}}`, i))
	}
	for i := 0; i < known; i++ {
		conn.Send("ZADD", redisKeyScheduled(ns), now-10, fmt.Sprintf(`{"name":"foo","id":"k%d","t":1,"args":{}}`, i))
	}
	_, err := conn.Do("")
	require.NoError(t, err)
	require.EqualValues(t, foreign+known, zsetSize(pool, redisKeyScheduled(ns)))

	re := newRequeuer(ns, pool, redisKeyScheduled(ns), []string{"foo"})

	// The first call passes the backlog and already moves a job.
	assert.Equal(t, requeueMoved, re.process())
	assert.Equal(t, foreign, re.scanOffset)
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))

	// Each further call starts behind the backlog and moves a full scan's worth.
	calls := 1
	for re.process() == requeueMoved {
		calls++
		assert.Equal(t, foreign, re.scanOffset)
		require.Less(t, calls, 50)
	}
	calls++
	assert.Equal(t, 1+(known-1+requeueScanLimit-1)/requeueScanLimit, calls)
	assert.EqualValues(t, known, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, foreign, zsetSize(pool, redisKeyScheduled(ns)))
}

// --- locks follow the queue a job was fetched from ---

func TestWorkerReleasesLockOfQueueJobWasFetchedFrom(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	ran := 0
	handler := func(*Job) error { ran++; return nil }
	jobTypes := map[string]*jobType{
		"foo": {Name: "foo", JobOptions: JobOptions{Priority: 1, MaxConcurrency: 1, MaxFails: 1}, IsGeneric: true, GenericHandler: handler},
		"bar": {Name: "bar", JobOptions: JobOptions{Priority: 1, MaxConcurrency: 1, MaxFails: 1}, IsGeneric: true, GenericHandler: handler},
	}
	redisDo(t, pool, "SET", redisKeyJobsConcurrency(ns, "foo"), 1)
	redisDo(t, pool, "SET", redisKeyJobsConcurrency(ns, "bar"), 1)

	// A job in queue "foo" whose JSON names another queue.
	redisDo(t, pool, "LPUSH", redisKeyJobs(ns, "foo"), `{"name":"bar","id":"misfiled","t":1,"args":{}}`)
	redisDo(t, pool, "LPUSH", redisKeyJobs(ns, "foo"), `{"name":"foo","id":"next","t":1,"args":{}}`)

	w := newWorker(ns, "1", pool, tstCtxType, nil, jobTypes, nil)

	job, err := w.fetchJob()
	require.NoError(t, err)
	require.NotNil(t, job)
	require.Equal(t, "misfiled", job.ID)
	w.processJob(job)

	assert.EqualValues(t, 0, getInt64(pool, redisKeyJobsLock(ns, "foo")))
	assert.EqualValues(t, 0, hgetInt64(pool, redisKeyJobsLockInfo(ns, "foo"), "1"))
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobsInProgress(ns, "1", "foo")))
	// The other queue's lock was never taken, so it must not have been released.
	assert.Nil(t, redisDo(t, pool, "GET", redisKeyJobsLock(ns, "bar")))
	assert.Nil(t, redisDo(t, pool, "HGET", redisKeyJobsLockInfo(ns, "bar"), "1"))

	// Queue "foo" is not blocked: its next job can be fetched.
	job, err = w.fetchJob()
	require.NoError(t, err)
	require.NotNil(t, job)
	assert.Equal(t, "next", job.ID)
	w.processJob(job)
	assert.Equal(t, 2, ran)
	assert.EqualValues(t, 0, getInt64(pool, redisKeyJobsLock(ns, "foo")))
}

// A unique job whose arguments were updated after it was enqueued runs with
// the new arguments and still leaves the in-progress list when it finishes.
func TestWorkerRemovesUpdatedUniqueJobFromInProgress(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	var got interface{}
	jobTypes := map[string]*jobType{
		"foo": {Name: "foo", JobOptions: JobOptions{Priority: 1, MaxConcurrency: 1, MaxFails: 1}, IsGeneric: true, GenericHandler: func(j *Job) error {
			got = j.Args["v"]
			return nil
		}},
	}
	redisDo(t, pool, "SET", redisKeyJobsConcurrency(ns, "foo"), 1)

	enqueuer := NewEnqueuer(ns, pool)
	job, err := enqueuer.EnqueueUniqueByKey("foo", Q{"v": "first"}, Q{"key": 1})
	require.NoError(t, err)
	require.NotNil(t, job)
	job, err = enqueuer.EnqueueUniqueByKey("foo", Q{"v": "second"}, Q{"key": 1})
	require.NoError(t, err)
	require.Nil(t, job) // a duplicate: only the stored arguments change
	require.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))

	w := newWorker(ns, "1", pool, tstCtxType, nil, jobTypes, nil)
	fetched, err := w.fetchJob()
	require.NoError(t, err)
	require.NotNil(t, fetched)
	w.processJob(fetched)

	assert.Equal(t, "second", got)
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobsInProgress(ns, "1", "foo")))
	assert.EqualValues(t, 0, getInt64(pool, redisKeyJobsLock(ns, "foo")))
}

// --- dead jobs that decode but cannot be encoded again ---

func TestRetryDeadJobKeepsJobItCannotEncode(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	client := NewClient(ns, pool)
	redisDo(t, pool, "SADD", redisKeyKnownJobs(ns), "foo")
	// Redis reads 1e999 as infinity, which it refuses to write back.
	known := `{"name":"foo","id":"inf","t":1,"args":{"x":1e999}}`
	unknown := `{"name":"nobody","id":"inf2","t":1,"args":{"x":1e999}}`
	redisDo(t, pool, "ZADD", redisKeyDead(ns), 1000, known)
	redisDo(t, pool, "ZADD", redisKeyDead(ns), 1000, unknown)
	redisDo(t, pool, "ZADD", redisKeyDead(ns), 1000, `{"name":"foo","id":"good","t":1,"args":{}}`)

	assert.Equal(t, ErrNotRetried, client.RetryDeadJob(1000, "inf"))
	assert.Equal(t, ErrNotRetried, client.RetryDeadJob(1000, "inf2"))
	assert.EqualValues(t, 3, zsetSize(pool, redisKeyDead(ns)))
	assert.EqualValues(t, 0, listSize(pool, redisKeyJobs(ns, "foo")))

	assert.NoError(t, client.RetryAllDeadJobs())
	assert.EqualValues(t, 1, listSize(pool, redisKeyJobs(ns, "foo")))
	assert.Equal(t, "good", jobOnQueue(pool, redisKeyJobs(ns, "foo")).ID)

	// Both are still in the dead set, byte for byte.
	members, err := redis.Strings(redisDo(t, pool, "ZRANGE", redisKeyDead(ns), 0, -1), nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{known, unknown}, members)
}

// --- periodic jobs whose arguments cannot be enqueued ---

func TestPeriodicallyEnqueueWithArgsRejectsArgsThatCannotBeEnqueued(t *testing.T) {
	pool := newTestPool(":6379")
	wp := NewWorkerPool(TestContext{}, 1, "work", pool)
	assert.Panics(t, func() { wp.PeriodicallyEnqueueWithArgs("* * * * *", "foo", nestedArgs(MaxJobArgsDepth+1)) })
	assert.Panics(t, func() {
		wp.PeriodicallyEnqueueWithArgs("* * * * *", "foo", Q{"a": strings.Repeat("x", MaxJobPayloadBytes)})
	})
	assert.NotPanics(t, func() { wp.PeriodicallyEnqueueWithArgs("* * * * *", "foo", nestedArgs(MaxJobArgsDepth)) })
}

func TestPeriodicEnqueuerContinuesPastJobItCannotEnqueue(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	setNowEpochSecondsMock(1468359453)
	defer resetNowEpochSecondsMock()

	var pjs []*periodicJob
	pjs = appendPeriodicJob(pjs, "0 * * * * *", "too_deep")
	pjs[0].args = nestedArgs(MaxJobArgsDepth + 1)
	pjs = appendPeriodicJob(pjs, "0 * * * * *", "after")
	redisDo(t, pool, "HSET", redisKeyPeriodicSchedules(ns), "stored",
		`{"name":"stored","job_name":"stored_job","spec":"* * * * *","enabled":true}`)

	pe := newPeriodicEnqueuer(ns, pool, pjs)
	assert.NoError(t, pe.enqueue())

	raws, err := redis.Strings(redisDo(t, pool, "ZRANGE", redisKeyScheduled(ns), 0, -1), nil)
	require.NoError(t, err)
	names := map[string]int{}
	for _, raw := range raws {
		job, err := newJob([]byte(raw), nil, nil)
		require.NoError(t, err)
		names[job.Name]++
	}
	assert.Equal(t, map[string]int{"after": 4, "stored_job": 4}, names)
	assert.EqualValues(t, 1468359453, getInt64(pool, redisKeyLastPeriodicEnqueue(ns)))
}

// --- connection pool use ---

// newSmallTestPool is a pool like the dashboard's: few connections, and
// callers wait for one rather than fail.
func newSmallTestPool(maxActive int) *redis.Pool {
	return &redis.Pool{
		MaxActive: maxActive,
		MaxIdle:   maxActive,
		Wait:      true,
		Dial: func() (redis.Conn, error) {
			return redis.Dial("tcp", ":6379")
		},
	}
}

// More concurrent callers than the pool has connections must all finish. A
// caller that holds one connection while waiting for a second never does once
// every connection is held that way.
func TestClientWorkerObservationsDoesNotDeadlockSmallPool(t *testing.T) {
	ns := "work"
	setup := newTestPool(":6379")
	cleanKeyspace(ns, setup)
	redisDo(t, setup, "SADD", redisKeyWorkerPools(ns), "pool1")
	redisDo(t, setup, "HMSET", redisKeyHeartbeat(ns, "pool1"),
		"heartbeat_at", nowEpochSeconds(), "started_at", nowEpochSeconds(),
		"job_names", "foo", "concurrency", 2, "worker_ids", "w1,w2", "host", "h", "pid", 1)

	for _, maxActive := range []int{1, 3} {
		pool := newSmallTestPool(maxActive)
		client := NewClient(ns, pool)

		const callers = 40
		within(t, 20*time.Second, fmt.Sprintf("%d concurrent WorkerObservations calls on a pool of %d", callers, maxActive), func() {
			start := make(chan struct{})
			errs := make(chan error, callers)
			for i := 0; i < callers; i++ {
				go func() {
					<-start
					_, err := client.WorkerObservations()
					errs <- err
				}()
			}
			close(start)
			for i := 0; i < callers; i++ {
				assert.NoError(t, <-errs)
			}
		})
		pool.Close()
	}
}

// Every Client and Enqueuer call completes on a pool with a single
// connection, which no function that takes two at once can do.
func TestClientWorksWithSingleConnectionPool(t *testing.T) {
	ns := "work"
	setup := newTestPool(":6379")
	cleanKeyspace(ns, setup)
	enqueuer := NewEnqueuer(ns, setup)
	_, err := enqueuer.Enqueue("foo", nil)
	require.NoError(t, err)
	_, err = enqueuer.EnqueueUniqueIn("foo", 1000, Q{"a": 1})
	require.NoError(t, err)
	redisDo(t, setup, "ZADD", redisKeyDead(ns), 1000, `{"name":"foo","id":"d1","t":1,"args":{}}`)
	redisDo(t, setup, "ZADD", redisKeyDead(ns), 1001, `{"name":"foo","id":"d2","t":1,"args":{}}`)
	redisDo(t, setup, "ZADD", redisKeyRetry(ns), 1000, `{"name":"foo","id":"r1","t":1,"args":{}}`)

	pool := newSmallTestPool(1)
	defer pool.Close()
	client := NewClient(ns, pool)
	single := NewEnqueuer(ns, pool)

	within(t, 20*time.Second, "the Client on a pool of one connection", func() {
		_, err := client.WorkerPoolHeartbeats()
		assert.NoError(t, err)
		_, err = client.WorkerObservations()
		assert.NoError(t, err)
		_, err = client.Queues()
		assert.NoError(t, err)
		scheduled, _, err := client.ScheduledJobs(1)
		assert.NoError(t, err)
		_, _, err = client.RetryJobs(1)
		assert.NoError(t, err)
		_, _, err = client.DeadJobs(1)
		assert.NoError(t, err)
		_, _, err = client.HistoryJobs(1, "")
		assert.NoError(t, err)
		_, err = client.HistoryCount()
		assert.NoError(t, err)
		assert.NoError(t, client.RetryDeadJob(1000, "d1"))
		assert.NoError(t, client.RetryAllDeadJobs())
		assert.NoError(t, client.DeleteRetryJob(1000, "r1"))
		if assert.Len(t, scheduled, 1) {
			assert.NoError(t, client.DeleteScheduledJob(scheduled[0].RunAt, scheduled[0].ID))
		}
		assert.NoError(t, client.DeleteAllDeadJobs())
		_, err = client.RedisInfo()
		assert.NoError(t, err)

		s := &PeriodicSchedule{Name: "s", JobName: "foo", Spec: "* * * * *", Enabled: true}
		assert.NoError(t, client.AddPeriodicSchedule(s))
		_, err = client.SeedPeriodicSchedule(s)
		assert.NoError(t, err)
		assert.NoError(t, client.DisablePeriodicSchedule("s"))
		_, err = client.RemovePendingPeriodicJobs("foo", "* * * * *")
		assert.NoError(t, err)
		_, err = client.PeriodicSchedules()
		assert.NoError(t, err)
		assert.NoError(t, client.DeletePeriodicSchedule("s"))

		_, err = single.Enqueue("foo", nil)
		assert.NoError(t, err)
		_, err = single.EnqueueIn("foo", 10, nil)
		assert.NoError(t, err)
		_, err = single.EnqueueUnique("foo", Q{"b": 1})
		assert.NoError(t, err)
		_, err = single.EnqueueWithOptions("foo", Q{"c": 1}, EnqueueOptions{Unique: true, Delay: time.Minute})
		assert.NoError(t, err)
	})
}

// The reaper cleans up a dead pool on one connection.
func TestDeadPoolReaperWorksWithSingleConnectionPool(t *testing.T) {
	ns := "work"
	setup := newTestPool(":6379")
	cleanKeyspace(ns, setup)

	redisDo(t, setup, "SADD", redisKeyWorkerPools(ns), "dead1")
	redisDo(t, setup, "HMSET", redisKeyHeartbeat(ns, "dead1"),
		"heartbeat_at", time.Now().Add(-time.Hour).Unix(), "job_names", "foo")
	redisDo(t, setup, "LPUSH", redisKeyJobsInProgress(ns, "dead1", "foo"), `{"name":"foo","id":"stuck","t":1,"args":{}}`)
	redisDo(t, setup, "SET", redisKeyJobsLock(ns, "foo"), 1)
	redisDo(t, setup, "HSET", redisKeyJobsLockInfo(ns, "foo"), "dead1", 1)

	pool := newSmallTestPool(1)
	defer pool.Close()
	reaper := newDeadPoolReaper(ns, pool, []string{"foo"})

	within(t, 20*time.Second, "deadPoolReaper.reap on a pool of one connection", func() {
		assert.NoError(t, reaper.reap())
	})

	assert.EqualValues(t, 1, listSize(setup, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, 0, listSize(setup, redisKeyJobsInProgress(ns, "dead1", "foo")))
	assert.EqualValues(t, 0, getInt64(setup, redisKeyJobsLock(ns, "foo")))
	members, err := redis.Strings(redisDo(t, setup, "SMEMBERS", redisKeyWorkerPools(ns)), nil)
	require.NoError(t, err)
	assert.Empty(t, members)
}

// A worker fetches, runs and finishes jobs, unique and undecodable ones
// included, on one connection.
func TestWorkerWorksWithSingleConnectionPool(t *testing.T) {
	ns := "work"
	setup := newTestPool(":6379")
	cleanKeyspace(ns, setup)

	enqueuer := NewEnqueuer(ns, setup)
	_, err := enqueuer.Enqueue("foo", nil)
	require.NoError(t, err)
	_, err = enqueuer.EnqueueUniqueByKey("foo", Q{"v": 1}, Q{"k": 1})
	require.NoError(t, err)
	redisDo(t, setup, "LPUSH", redisKeyJobs(ns, "foo"), "not json")

	ran := 0
	jobTypes := map[string]*jobType{
		"foo": {Name: "foo", JobOptions: JobOptions{Priority: 1, MaxFails: 1}, IsGeneric: true, GenericHandler: func(*Job) error { ran++; return nil }},
	}
	pool := newSmallTestPool(1)
	defer pool.Close()
	w := newWorker(ns, "1", pool, tstCtxType, nil, jobTypes, nil)

	within(t, 20*time.Second, "a worker on a pool of one connection", func() {
		for i := 0; i < 4; i++ {
			job, err := w.fetchJob()
			if err != nil || job == nil {
				continue
			}
			w.processJob(job)
		}
	})
	assert.Equal(t, 2, ran)
	assert.EqualValues(t, 0, listSize(setup, redisKeyJobs(ns, "foo")))
	assert.EqualValues(t, 0, listSize(setup, redisKeyJobsInProgress(ns, "1", "foo")))
	assert.EqualValues(t, 1, zsetSize(setup, redisKeyDead(ns)))
}
