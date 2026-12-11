package work

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSeedPeriodicScheduleMatchesEnqueuer(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	setNowEpochSecondsMock(1468359453)
	defer resetNowEpochSecondsMock()

	client := NewClient(ns, pool)
	s := &PeriodicSchedule{Name: "every minute", JobName: "foo", Spec: "* * * * *", Args: map[string]interface{}{"a": "b"}, Enabled: true}
	assert.NoError(t, client.AddPeriodicSchedule(s))

	seeded, err := client.SeedPeriodicSchedule(s)
	assert.NoError(t, err)
	assert.Equal(t, 4, seeded)
	assert.EqualValues(t, 4, zsetSize(pool, redisKeyScheduled(ns)))

	// The enqueuer creates byte-identical jobs, so it adds nothing new.
	pe := newPeriodicEnqueuer(ns, pool, nil)
	assert.NoError(t, pe.enqueue())
	assert.EqualValues(t, 4, zsetSize(pool, redisKeyScheduled(ns)))

	// Seeding twice is also a no-op.
	_, err = client.SeedPeriodicSchedule(s)
	assert.NoError(t, err)
	assert.EqualValues(t, 4, zsetSize(pool, redisKeyScheduled(ns)))
}

func TestSeedPeriodicScheduleSkipsDisabledAndRejectsBadSpec(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)
	client := NewClient(ns, pool)

	seeded, err := client.SeedPeriodicSchedule(&PeriodicSchedule{JobName: "foo", Spec: "* * * * *", Enabled: false})
	assert.NoError(t, err)
	assert.Equal(t, 0, seeded)

	_, err = client.SeedPeriodicSchedule(&PeriodicSchedule{JobName: "foo", Spec: "every tuesday", Enabled: true})
	assert.Error(t, err)
	assert.EqualValues(t, 0, zsetSize(pool, redisKeyScheduled(ns)))
}

func TestRemovePendingPeriodicJobs(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)

	setNowEpochSecondsMock(1468359453)
	defer resetNowEpochSecondsMock()

	client := NewClient(ns, pool)
	minute := &PeriodicSchedule{Name: "a", JobName: "foo", Spec: "* * * * *", Enabled: true}
	other := &PeriodicSchedule{Name: "b", JobName: "bar", Spec: "* * * * *", Enabled: true}
	_, err := client.SeedPeriodicSchedule(minute)
	assert.NoError(t, err)
	_, err = client.SeedPeriodicSchedule(other)
	assert.NoError(t, err)
	// A job someone enqueued by hand for the same job name must survive.
	_, err = NewEnqueuer(ns, pool).EnqueueIn("foo", 60, nil)
	assert.NoError(t, err)
	assert.EqualValues(t, 9, zsetSize(pool, redisKeyScheduled(ns)))

	removed, err := client.RemovePendingPeriodicJobs("foo", "* * * * *")
	assert.NoError(t, err)
	assert.Equal(t, 4, removed)
	assert.EqualValues(t, 5, zsetSize(pool, redisKeyScheduled(ns)))
}

func TestPeriodicScheduleLookup(t *testing.T) {
	pool := newTestPool(":6379")
	ns := "work"
	cleanKeyspace(ns, pool)
	client := NewClient(ns, pool)

	got, err := client.PeriodicSchedule("missing")
	assert.NoError(t, err)
	assert.Nil(t, got)

	assert.NoError(t, client.AddPeriodicSchedule(&PeriodicSchedule{Name: "a", JobName: "foo", Spec: "0 * * * *", Enabled: true}))
	got, err = client.PeriodicSchedule("a")
	assert.NoError(t, err)
	assert.Equal(t, "foo", got.JobName)
}
