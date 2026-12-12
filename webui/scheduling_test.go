package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LarnTechKe/work"
	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
)

const schedNS = "webuitest"

// startHandlingPool runs a worker pool that handles jobNames, so its heartbeat
// lists them as handled. Jobs record their arguments on ran.
func startHandlingPool(t *testing.T, pool *redis.Pool, ran chan<- map[string]interface{}, jobNames ...string) *work.WorkerPool {
	t.Helper()
	wp := work.NewWorkerPool(TestContext{}, 2, schedNS, pool)
	for _, name := range jobNames {
		wp.Job(name, func(job *work.Job) error {
			if ran != nil {
				ran <- job.Args
			}
			return nil
		})
	}
	wp.Start()
	time.Sleep(50 * time.Millisecond)
	return wp
}

// uiRequest builds a request the way the bundled UI sends one: always with a
// JSON content type and the workspace it is working in.
func uiRequest(method, path string, body io.Reader) *http.Request {
	request, _ := http.NewRequest(method, path, body)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(headerWorkspace, "default")
	return request
}

func call(s *Server, method, path string, body interface{}) (int, map[string]interface{}, []byte) {
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	recorder := httptest.NewRecorder()
	request := uiRequest(method, path, reader)
	s.ServeHTTP(recorder, request)
	var decoded map[string]interface{}
	json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder.Code, decoded, recorder.Body.Bytes()
}

func scheduledCount(pool *redis.Pool) int {
	conn := pool.Get()
	defer conn.Close()
	n, _ := redis.Int(conn.Do("ZCARD", schedNS+":scheduled"))
	return n
}

func TestJobNamesListsHandledJobs(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	wp := startHandlingPool(t, pool, nil, "send_email", "cleanup")
	defer wp.Stop()
	// A queue nobody handles, as a mistyped name leaves behind.
	work.NewEnqueuer(schedNS, pool).Enqueue("sned_email", nil)

	s := NewServer(schedNS, pool, ":6666")
	code, res, _ := call(s, "GET", "/api/job_names", nil)
	assert.Equal(t, 200, code)

	jobs := res["jobs"].([]interface{})
	assert.Len(t, jobs, 2)
	assert.Equal(t, "cleanup", jobs[0].(map[string]interface{})["name"])
	assert.EqualValues(t, 1, jobs[0].(map[string]interface{})["pools"])
	assert.Equal(t, []interface{}{"sned_email"}, res["unhandled"])
	// Nothing has run here yet, so payloads default to a body.
	assert.Equal(t, true, res["body_wrapped"])
	assert.Equal(t, true, jobs[0].(map[string]interface{})["body_wrapped"])
	assert.NotEmpty(t, res["timezone"])
}

func TestJobNamesDetectsBodyWrappedPayloads(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	ran := make(chan map[string]interface{}, 4)
	wp := startHandlingPool(t, pool, ran, "wrapped", "plain", "never_ran")
	defer wp.Stop()

	enqueuer := work.NewEnqueuer(schedNS, pool)
	enqueuer.Enqueue("wrapped", work.Q{"body": `{"id":1}`})
	<-ran
	time.Sleep(50 * time.Millisecond)
	enqueuer.Enqueue("plain", work.Q{"id": 1})
	<-ran
	time.Sleep(50 * time.Millisecond)

	s := NewServer(schedNS, pool, ":6666")
	_, res, _ := call(s, "GET", "/api/job_names", nil)
	byName := map[string]bool{}
	for _, j := range res["jobs"].([]interface{}) {
		m := j.(map[string]interface{})
		byName[m["name"].(string)] = m["body_wrapped"].(bool)
	}
	assert.True(t, byName["wrapped"])
	assert.False(t, byName["plain"])
	// No history of its own: follows the namespace's most recent job.
	assert.Equal(t, res["body_wrapped"], byName["never_ran"])
}

func TestCronPreview(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	s := NewServer(schedNS, pool, ":6666")

	code, res, _ := call(s, "GET", "/api/cron_preview?spec=*/5+*+*+*+*&n=3", nil)
	assert.Equal(t, 200, code)
	runs := res["next_runs"].([]interface{})
	assert.Len(t, runs, 3)
	assert.EqualValues(t, 300, runs[1].(float64)-runs[0].(float64))

	code, res, _ = call(s, "GET", "/api/cron_preview?spec=every+tuesday", nil)
	assert.Equal(t, 400, code)
	assert.Contains(t, res["error"], "not a valid cron expression")

	code, _, _ = call(s, "GET", "/api/cron_preview?spec=", nil)
	assert.Equal(t, 400, code)
}

func TestAddScheduleValidates(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	wp := startHandlingPool(t, pool, nil, "cleanup")
	defer wp.Stop()
	s := NewServer(schedNS, pool, ":6666")

	for _, tc := range []struct {
		body map[string]interface{}
		want string
	}{
		{map[string]interface{}{"name": " ", "job_name": "cleanup", "spec": "* * * * *"}, "give the schedule a name"},
		{map[string]interface{}{"name": "a", "job_name": "", "spec": "* * * * *"}, "choose the job"},
		{map[string]interface{}{"name": "a", "job_name": "cleanup", "spec": "nope"}, "not a valid cron expression"},
		{map[string]interface{}{"name": "a", "job_name": "cleanpu", "spec": "* * * * *"}, "no running worker"},
	} {
		code, res, _ := call(s, "POST", "/api/periodic_schedules", tc.body)
		assert.Equal(t, 400, code, tc.want)
		assert.Contains(t, res["error"], tc.want)
	}
	assert.Equal(t, 0, scheduledCount(pool), "a rejected schedule must not create jobs")

	// An unknown job name is accepted only when asked for.
	code, _, _ := call(s, "POST", "/api/periodic_schedules", map[string]interface{}{"name": "later", "job_name": "not_deployed_yet", "spec": "0 0 1 1 *", "enabled": true, "allow_unknown": true})
	assert.Equal(t, 200, code)
}

func TestScheduleLifecycleSeedsAndClears(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	wp := startHandlingPool(t, pool, nil, "cleanup")
	// Stop the pool so its requeuer cannot move the seeded jobs mid-test; its
	// heartbeat is removed with it, so later calls allow the unknown job.
	s := NewServer(schedNS, pool, ":6666")

	// No arguments at all is fine.
	code, res, _ := call(s, "POST", "/api/periodic_schedules", map[string]interface{}{"name": "Every minute", "job_name": "cleanup", "spec": "* * * * *", "enabled": true})
	assert.Equal(t, 200, code)
	wp.Stop()
	assert.EqualValues(t, 4, res["seeded"])
	assert.Equal(t, false, res["updated"])
	assert.Equal(t, 4, scheduledCount(pool), "the first ticks exist as soon as the schedule is saved")

	client := work.NewClient(schedNS, pool)
	saved, _ := client.PeriodicSchedule("Every minute")
	assert.Nil(t, saved.Args)
	created := saved.CreatedAt

	// Pausing removes what was created ahead; enabling puts it back.
	code, res, _ = call(s, "POST", "/api/periodic_schedules/Every%20minute/disable", nil)
	assert.Equal(t, 200, code)
	assert.EqualValues(t, 4, res["removed"])
	assert.Equal(t, 0, scheduledCount(pool))

	code, _, _ = call(s, "POST", "/api/periodic_schedules/Every%20minute/enable", nil)
	assert.Equal(t, 200, code)
	assert.Equal(t, 4, scheduledCount(pool))

	// Editing replaces the pending jobs and keeps the creation time.
	code, res, _ = call(s, "POST", "/api/periodic_schedules", map[string]interface{}{"name": "Every minute", "job_name": "cleanup", "spec": "*/2 * * * *", "args": map[string]interface{}{"days": 30}, "enabled": true, "allow_unknown": true})
	assert.Equal(t, 200, code)
	assert.Equal(t, true, res["updated"])
	assert.Equal(t, 2, scheduledCount(pool))
	saved, _ = client.PeriodicSchedule("Every minute")
	assert.Equal(t, created, saved.CreatedAt)
	assert.Equal(t, "*/2 * * * *", saved.Spec)

	code, _, _ = call(s, "DELETE", "/api/periodic_schedules/Every%20minute", nil)
	assert.Equal(t, 200, code)
	assert.Equal(t, 0, scheduledCount(pool))

	code, _, _ = call(s, "POST", "/api/periodic_schedules/Every%20minute/enable", nil)
	assert.Equal(t, 404, code)
}

func TestRunScheduleNowAndListHealth(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	ran := make(chan map[string]interface{}, 4)
	wp := startHandlingPool(t, pool, ran, "cleanup")
	defer wp.Stop()
	s := NewServer(schedNS, pool, ":6666")

	code, _, _ := call(s, "POST", "/api/periodic_schedules", map[string]interface{}{"name": "yearly", "job_name": "cleanup", "spec": "0 0 1 1 *", "args": map[string]interface{}{"body": `{"days":30}`}, "enabled": true})
	assert.Equal(t, 200, code)

	code, res, _ := call(s, "POST", "/api/periodic_schedules/yearly/run", nil)
	assert.Equal(t, 200, code)
	assert.Equal(t, "cleanup", res["name"])
	select {
	case args := <-ran:
		assert.Equal(t, `{"days":30}`, args["body"])
	case <-time.After(3 * time.Second):
		t.Fatal("the job did not run")
	}

	recorder := httptest.NewRecorder()
	request, _ := http.NewRequest("GET", "/api/periodic_schedules", nil)
	s.ServeHTTP(recorder, request)
	var list []map[string]interface{}
	assert.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &list))
	assert.Len(t, list, 1)
	assert.Equal(t, true, list[0]["handled"])
	assert.Len(t, list[0]["next_runs"], 3)
	assert.Empty(t, list[0]["recent"], "a yearly schedule saved just now has no past ticks")
}

func TestScheduleHealthReportsMissedAndRanTicks(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	s := NewServer(schedNS, pool, ":6666")
	client := work.NewClient(schedNS, pool)

	// An every-minute schedule last changed ten minutes ago.
	assert.NoError(t, client.AddPeriodicSchedule(&work.PeriodicSchedule{Name: "m", JobName: "cleanup", Spec: "* * * * *", Enabled: true}))
	conn := pool.Get()
	raw, _ := redis.Bytes(conn.Do("HGET", schedNS+":periodic_schedules", "m"))
	var stored work.PeriodicSchedule
	json.Unmarshal(raw, &stored)
	stored.UpdatedAt = time.Now().Add(-10 * time.Minute).Unix()
	raw, _ = json.Marshal(stored)
	conn.Do("HSET", schedNS+":periodic_schedules", "m", raw)

	// Record one of its ticks, five minutes back, as having run.
	tick := time.Now().Add(-5 * time.Minute).Truncate(time.Minute).Unix()
	id := work.PeriodicJobID("cleanup", "* * * * *", tick)
	entry, _ := json.Marshal(map[string]interface{}{"completed_at": tick + 1, "status": "success", "name": "cleanup", "id": id, "t": tick})
	conn.Do("HSET", schedNS+":history:index", id, entry)
	conn.Close()

	recorder := httptest.NewRecorder()
	request, _ := http.NewRequest("GET", "/api/periodic_schedules", nil)
	s.ServeHTTP(recorder, request)
	var list []map[string]interface{}
	assert.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &list))
	assert.Equal(t, false, list[0]["handled"])

	statuses := map[string]int{}
	for _, r := range list[0]["recent"].([]interface{}) {
		run := r.(map[string]interface{})
		if int64(run["at"].(float64)) == tick {
			assert.Equal(t, "success", run["status"])
		}
		statuses[run["status"].(string)]++
	}
	assert.Equal(t, 1, statuses["success"])
	assert.GreaterOrEqual(t, statuses["missed"], 7)
}

func TestEnqueueRejectsUnknownJobAndAllowsNoArgs(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	ran := make(chan map[string]interface{}, 2)
	wp := startHandlingPool(t, pool, ran, "cleanup")
	defer wp.Stop()
	s := NewServer(schedNS, pool, ":6666")

	code, res, _ := call(s, "POST", "/api/enqueue", map[string]interface{}{"job_name": "cleanpu"})
	assert.Equal(t, 400, code)
	assert.Contains(t, res["error"], "no running worker")

	// No args key at all.
	code, _, _ = call(s, "POST", "/api/enqueue", map[string]interface{}{"job_name": "cleanup"})
	assert.Equal(t, 200, code)
	select {
	case args := <-ran:
		assert.Empty(t, args)
	case <-time.After(3 * time.Second):
		t.Fatal("the job did not run")
	}

	code, _, _ = call(s, "POST", "/api/enqueue", map[string]interface{}{"job_name": "not_deployed_yet", "allow_unknown": true, "delay": 3600})
	assert.Equal(t, 200, code)
}
