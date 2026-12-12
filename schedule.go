package work

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/robfig/cron/v3"
)

// PeriodicSchedule represents a named recurring job schedule stored in Redis.
// Unlike code-defined schedules via PeriodicallyEnqueue, these can be created,
// modified, and deleted at runtime through the Client API.
type PeriodicSchedule struct {
	Name      string                 `json:"name"`
	JobName   string                 `json:"job_name"`
	Spec      string                 `json:"spec"`
	Args      map[string]interface{} `json:"args,omitempty"`
	Enabled   bool                   `json:"enabled"`
	CreatedAt int64                  `json:"created_at"`
	UpdatedAt int64                  `json:"updated_at"`
}

// PeriodicSchedules returns all periodic schedules stored in Redis.
func (c *Client) PeriodicSchedules() ([]*PeriodicSchedule, error) {
	conn := c.pool.Get()
	defer conn.Close()

	vals, err := redis.StringMap(conn.Do("HGETALL", redisKeyPeriodicSchedules(c.namespace)))
	if err != nil {
		return nil, err
	}

	schedules := make([]*PeriodicSchedule, 0, len(vals))
	for _, v := range vals {
		var s PeriodicSchedule
		if err := json.Unmarshal([]byte(v), &s); err != nil {
			logError("client.periodic_schedules.unmarshal", err)
			continue
		}
		schedules = append(schedules, &s)
	}

	return schedules, nil
}

// AddPeriodicSchedule adds or updates a named periodic schedule in Redis.
// The schedule will be picked up by the periodic enqueuer on its next cycle.
//
// It returns an error without storing anything when the schedule has no name,
// its job name does not pass ValidateJobName, its cron expression does not
// parse or never fires (see ParsePeriodicSpec), or its arguments are too large
// or too deeply nested to enqueue.
func (c *Client) AddPeriodicSchedule(schedule *PeriodicSchedule) error {
	if schedule.Name == "" {
		return fmt.Errorf("work: the periodic schedule has no name")
	}
	if _, err := ParsePeriodicSpec(schedule.Spec); err != nil {
		return err
	}
	probe := &Job{Name: schedule.JobName, ID: makeUniquePeriodicID(schedule.JobName, schedule.Spec, 0), Args: schedule.Args}
	if _, err := probe.serializeChecked(); err != nil {
		return err
	}

	now := time.Now().Unix()
	if schedule.CreatedAt == 0 {
		schedule.CreatedAt = now
	}
	schedule.UpdatedAt = now

	data, err := json.Marshal(schedule)
	if err != nil {
		return err
	}

	conn := c.pool.Get()
	defer conn.Close()

	_, err = conn.Do("HSET", redisKeyPeriodicSchedules(c.namespace), schedule.Name, data)
	return err
}

// DeletePeriodicSchedule removes a named periodic schedule from Redis.
func (c *Client) DeletePeriodicSchedule(name string) error {
	conn := c.pool.Get()
	defer conn.Close()

	_, err := conn.Do("HDEL", redisKeyPeriodicSchedules(c.namespace), name)
	return err
}

// EnablePeriodicSchedule enables a previously disabled schedule.
func (c *Client) EnablePeriodicSchedule(name string) error {
	return c.setScheduleEnabled(name, true)
}

// DisablePeriodicSchedule disables a schedule without removing it.
func (c *Client) DisablePeriodicSchedule(name string) error {
	return c.setScheduleEnabled(name, false)
}

func (c *Client) setScheduleEnabled(name string, enabled bool) error {
	conn := c.pool.Get()
	defer conn.Close()

	data, err := redis.Bytes(conn.Do("HGET", redisKeyPeriodicSchedules(c.namespace), name))
	if err != nil {
		return err
	}

	var s PeriodicSchedule
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}

	s.Enabled = enabled
	s.UpdatedAt = time.Now().Unix()

	newData, err := json.Marshal(&s)
	if err != nil {
		return err
	}

	_, err = conn.Do("HSET", redisKeyPeriodicSchedules(c.namespace), name, newData)
	return err
}

// PeriodicHorizon is how far ahead the periodic enqueuer creates jobs.
const PeriodicHorizon = periodicEnqueuerHorizon

// periodicSpecParser reads the cron expressions of Redis-stored schedules.
var periodicSpecParser = cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// ParsePeriodicSpec parses a cron expression the way the periodic enqueuer
// does for Redis-stored schedules: five fields, or six with leading seconds.
// An expression that parses but never fires, such as "0 0 30 2 *" (the 30th of
// February), is an error.
func ParsePeriodicSpec(spec string) (cron.Schedule, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, fmt.Errorf("the cron expression is empty")
	}
	schedule, err := periodicSpecParser.Parse(spec)
	if err != nil {
		return nil, err
	}
	if !scheduleFires(schedule) {
		return nil, fmt.Errorf("the cron expression %q never fires", spec)
	}
	return schedule, nil
}

// scheduleFires reports whether a schedule has a next run. The cron library
// returns the zero time for an expression that matches no date.
func scheduleFires(schedule cron.Schedule) bool {
	now := time.Now()
	return schedule.Next(now).After(now)
}

// maxPeriodicTicks bounds how many runs of one schedule are created per pass.
// At one run a second the horizon holds 240.
const maxPeriodicTicks = 1000

// periodicTicks returns the times at which a schedule fires after now and
// before horizon. It stops as soon as the schedule stops advancing: a schedule
// that never fires answers Next with the zero time, which is before any
// horizon and would otherwise never end the loop.
func periodicTicks(schedule cron.Schedule, now, horizon time.Time) []time.Time {
	var ticks []time.Time
	prev := now
	for len(ticks) < maxPeriodicTicks {
		t := schedule.Next(prev)
		if t.IsZero() || !t.After(prev) || !t.Before(horizon) {
			break
		}
		ticks = append(ticks, t)
		prev = t
	}
	return ticks
}

// PeriodicJobID is the ID of the job a schedule enqueues for one tick.
func PeriodicJobID(jobName, spec string, epoch int64) string {
	return makeUniquePeriodicID(jobName, spec, epoch)
}

// PeriodicSchedule returns one schedule by name, or nil when there is none.
func (c *Client) PeriodicSchedule(name string) (*PeriodicSchedule, error) {
	conn := c.pool.Get()
	defer conn.Close()

	data, err := redis.Bytes(conn.Do("HGET", redisKeyPeriodicSchedules(c.namespace), name))
	if err == redis.ErrNil {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	var s PeriodicSchedule
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// SeedPeriodicSchedule creates the jobs of an enabled schedule that fall inside
// the enqueuer's horizon, exactly as the periodic enqueuer would. Worker pools
// read schedules every couple of minutes, so without this the first ticks of a
// new or re-enabled schedule are missed. Jobs are byte-identical to the
// enqueuer's, so seeding never duplicates a tick. It returns how many ticks
// fall inside the horizon.
func (c *Client) SeedPeriodicSchedule(s *PeriodicSchedule) (int, error) {
	if !s.Enabled {
		return 0, nil
	}
	if err := ValidateJobName(s.JobName); err != nil {
		return 0, err
	}
	schedule, err := ParsePeriodicSpec(s.Spec)
	if err != nil {
		return 0, err
	}

	conn := c.pool.Get()
	defer conn.Close()

	now := time.Unix(nowEpochSeconds(), 0)
	horizon := now.Add(periodicEnqueuerHorizon)
	seeded := 0
	for _, t := range periodicTicks(schedule, now, horizon) {
		epoch := t.Unix()
		job := &Job{
			Name:       s.JobName,
			ID:         makeUniquePeriodicID(s.JobName, s.Spec, epoch),
			EnqueuedAt: epoch,
			Args:       s.Args,
		}
		rawJSON, err := job.serializeChecked()
		if err != nil {
			return seeded, err
		}
		if _, err := conn.Do("ZADD", redisKeyScheduled(c.namespace), epoch, rawJSON); err != nil {
			return seeded, err
		}
		seeded++
	}
	return seeded, nil
}

// RemovePendingPeriodicJobs deletes the not-yet-run jobs a schedule has already
// placed in the scheduled set, so pausing, deleting or changing a schedule
// takes effect at once instead of after the jobs created ahead of time run.
// It returns how many jobs it removed.
func (c *Client) RemovePendingPeriodicJobs(jobName, spec string) (int, error) {
	conn := c.pool.Get()
	defer conn.Close()

	prefix := fmt.Sprintf("periodic:%s:%s:", jobName, spec)
	key := redisKeyScheduled(c.namespace)
	// Periodic jobs are created at most one horizon ahead.
	until := nowEpochSeconds() + int64(2*periodicEnqueuerHorizon/time.Second)

	raws, err := redis.ByteSlices(conn.Do("ZRANGEBYSCORE", key, "-inf", until))
	if err != nil {
		return 0, err
	}

	removed := 0
	for _, raw := range raws {
		var job Job
		if err := json.Unmarshal(raw, &job); err != nil {
			continue
		}
		if job.Name != jobName || !strings.HasPrefix(job.ID, prefix) {
			continue
		}
		n, err := redis.Int(conn.Do("ZREM", key, raw))
		if err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}
