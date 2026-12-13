package work

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/robfig/cron/v3"
)

const (
	periodicEnqueuerSleep   = 2 * time.Minute
	periodicEnqueuerHorizon = 4 * time.Minute
)

type periodicEnqueuer struct {
	namespace             string
	pool                  *redis.Pool
	periodicJobs          []*periodicJob
	scheduledPeriodicJobs []*scheduledPeriodicJob
	stopChan              chan struct{}
	doneStoppingChan      chan struct{}
}

type periodicJob struct {
	jobName  string
	spec     string
	schedule cron.Schedule
	args     map[string]interface{}
}

type scheduledPeriodicJob struct {
	scheduledAt      time.Time
	scheduledAtEpoch int64
	*periodicJob
}

func newPeriodicEnqueuer(namespace string, pool *redis.Pool, periodicJobs []*periodicJob) *periodicEnqueuer {
	return &periodicEnqueuer{
		namespace:        namespace,
		pool:             pool,
		periodicJobs:     periodicJobs,
		stopChan:         make(chan struct{}),
		doneStoppingChan: make(chan struct{}),
	}
}

func (pe *periodicEnqueuer) start() {
	go pe.loop()
}

func (pe *periodicEnqueuer) stop() {
	pe.stopChan <- struct{}{}
	<-pe.doneStoppingChan
}

func (pe *periodicEnqueuer) loop() {
	// Begin reaping periodically
	timer := time.NewTimer(periodicEnqueuerSleep + time.Duration(rand.Intn(30))*time.Second)
	defer timer.Stop()

	if pe.shouldEnqueue() {
		err := pe.enqueue()
		if err != nil {
			logError("periodic_enqueuer.loop.enqueue", err)
		}
	}

	for {
		select {
		case <-pe.stopChan:
			pe.doneStoppingChan <- struct{}{}
			return
		case <-timer.C:
			timer.Reset(periodicEnqueuerSleep + time.Duration(rand.Intn(30))*time.Second)
			if pe.shouldEnqueue() {
				err := pe.enqueue()
				if err != nil {
					logError("periodic_enqueuer.loop.enqueue", err)
				}
			}
		}
	}
}

func (pe *periodicEnqueuer) enqueue() error {
	now := nowEpochSeconds()
	nowTime := time.Unix(now, 0)
	horizon := nowTime.Add(periodicEnqueuerHorizon)

	conn := pe.pool.Get()
	defer conn.Close()

	// Enqueue code-defined periodic jobs
	for _, pj := range pe.periodicJobs {
		if !scheduleFires(pj.schedule) {
			logError("periodic_enqueuer.enqueue", fmt.Errorf("skipping periodic job %s: the cron expression %q never fires", pj.jobName, pj.spec))
			continue
		}
		// One job that cannot be enqueued must not keep the others, or the
		// Redis-stored schedules, from running.
		if err := pe.enqueuePeriodicJob(conn, pj, nowTime, horizon); err != nil {
			logError("periodic_enqueuer.enqueue_periodic_job", fmt.Errorf("skipping periodic job %s: %v", pj.jobName, err))
			continue
		}
	}

	// Enqueue Redis-stored periodic schedules
	if err := pe.enqueueRedisSchedules(conn, nowTime, horizon); err != nil {
		logError("periodic_enqueuer.enqueue_redis_schedules", err)
		// Don't return error - Redis schedules failing shouldn't block code-defined ones
	}

	_, err := conn.Do("SET", redisKeyLastPeriodicEnqueue(pe.namespace), now)

	return err
}

func (pe *periodicEnqueuer) enqueuePeriodicJob(conn redis.Conn, pj *periodicJob, nowTime time.Time, horizon time.Time) error {
	for _, t := range periodicTicks(pj.schedule, nowTime, horizon) {
		epoch := t.Unix()
		id := makeUniquePeriodicID(pj.jobName, pj.spec, epoch)

		job := &Job{
			Name: pj.jobName,
			ID:   id,

			// This is technically wrong, but this lets the bytes be identical for the same periodic job instance. If we don't do this, we'd need to use a different approach -- probably giving each periodic job its own history of the past 100 periodic jobs, and only scheduling a job if it's not in the history.
			EnqueuedAt: epoch,
			Args:       pj.args,
		}

		rawJSON, err := job.serializeChecked()
		if err != nil {
			return err
		}

		_, err = conn.Do("ZADD", redisKeyScheduled(pe.namespace), epoch, rawJSON)
		if err != nil {
			return err
		}
	}
	return nil
}

func (pe *periodicEnqueuer) enqueueRedisSchedules(conn redis.Conn, nowTime time.Time, horizon time.Time) error {
	vals, err := redis.StringMap(conn.Do("HGETALL", redisKeyPeriodicSchedules(pe.namespace)))
	if err != nil {
		if err == redis.ErrNil {
			return nil
		}
		return err
	}

	for _, v := range vals {
		var s PeriodicSchedule
		if err := json.Unmarshal([]byte(v), &s); err != nil {
			logError("periodic_enqueuer.parse_redis_schedule", err)
			continue
		}

		if !s.Enabled {
			continue
		}

		// A stored schedule that cannot run is skipped, and reported once per
		// pass, so that it cannot hold up the other schedules.
		schedule, err := ParsePeriodicSpec(s.Spec)
		if err != nil {
			logError("periodic_enqueuer.parse_cron_spec", fmt.Errorf("skipping schedule %q: %v", s.Name, err))
			continue
		}
		if err := ValidateJobName(s.JobName); err != nil {
			logError("periodic_enqueuer.job_name", fmt.Errorf("skipping schedule %q: %v", s.Name, err))
			continue
		}

		pj := &periodicJob{
			jobName:  s.JobName,
			spec:     s.Spec,
			schedule: schedule,
			args:     s.Args,
		}

		if err := pe.enqueuePeriodicJob(conn, pj, nowTime, horizon); err != nil {
			logError("periodic_enqueuer.enqueue_redis_periodic_job", err)
			continue
		}
	}

	return nil
}

func (pe *periodicEnqueuer) shouldEnqueue() bool {
	conn := pe.pool.Get()
	defer conn.Close()

	lastEnqueue, err := redis.Int64(conn.Do("GET", redisKeyLastPeriodicEnqueue(pe.namespace)))
	if err == redis.ErrNil {
		return true
	} else if err != nil {
		logError("periodic_enqueuer.should_enqueue", err)
		return true
	}

	return lastEnqueue < (nowEpochSeconds() - int64(periodicEnqueuerSleep/time.Minute))
}

func makeUniquePeriodicID(name, spec string, epoch int64) string {
	return fmt.Sprintf("periodic:%s:%s:%d", name, spec, epoch)
}
