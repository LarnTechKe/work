package work

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

const fetchKeysPerJobType = 6

type worker struct {
	workerID      string
	poolID        string
	namespace     string
	pool          *redis.Pool
	jobTypes      map[string]*jobType
	sleepBackoffs []int64
	middleware    []*middlewareHandler
	contextType  reflect.Type
	contextValue reflect.Value // pre-allocated, reused across jobs

	redisFetchScript *redis.Script
	sampler          prioritySampler
	*observer

	stopChan         chan struct{}
	doneStoppingChan chan struct{}

	drainChan        chan struct{}
	doneDrainingChan chan struct{}
}

func newWorker(namespace string, poolID string, pool *redis.Pool, contextType reflect.Type, middleware []*middlewareHandler, jobTypes map[string]*jobType, sleepBackoffs []int64) *worker {
	workerID := makeIdentifier()
	ob := newObserver(namespace, pool, workerID)

	if len(sleepBackoffs) == 0 {
		sleepBackoffs = sleepBackoffsInMilliseconds
	}

	w := &worker{
		workerID:      workerID,
		poolID:        poolID,
		namespace:     namespace,
		pool:          pool,
		contextType:   contextType,
		sleepBackoffs: sleepBackoffs,

		observer: ob,

		stopChan:         make(chan struct{}),
		doneStoppingChan: make(chan struct{}),

		drainChan:        make(chan struct{}),
		doneDrainingChan: make(chan struct{}),
	}

	w.contextValue = reflect.New(w.contextType)
	w.updateMiddlewareAndJobTypes(middleware, jobTypes)

	return w
}

// note: can't be called while the thing is started
func (w *worker) updateMiddlewareAndJobTypes(middleware []*middlewareHandler, jobTypes map[string]*jobType) {
	w.middleware = middleware
	sampler := prioritySampler{}
	for _, jt := range jobTypes {
		sampler.add(jt.Priority,
			redisKeyJobs(w.namespace, jt.Name),
			redisKeyJobsInProgress(w.namespace, w.poolID, jt.Name),
			redisKeyJobsPaused(w.namespace, jt.Name),
			redisKeyJobsLock(w.namespace, jt.Name),
			redisKeyJobsLockInfo(w.namespace, jt.Name),
			redisKeyJobsConcurrency(w.namespace, jt.Name))
	}
	w.sampler = sampler
	w.jobTypes = jobTypes
	w.redisFetchScript = redis.NewScript(len(jobTypes)*fetchKeysPerJobType, redisLuaFetchJob)
}

func (w *worker) start() {
	go w.loop()
	go w.observer.start()
}

func (w *worker) stop() {
	w.stopChan <- struct{}{}
	<-w.doneStoppingChan
	w.observer.drain()
	w.observer.stop()
}

func (w *worker) drain() {
	w.drainChan <- struct{}{}
	<-w.doneDrainingChan
	w.observer.drain()
}

var sleepBackoffsInMilliseconds = []int64{0, 10, 100, 1000, 5000}

func (w *worker) loop() {
	var drained bool
	var consequtiveNoJobs int64

	// Begin immediately. We'll change the duration on each tick with a timer.Reset()
	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-w.stopChan:
			w.doneStoppingChan <- struct{}{}
			return
		case <-w.drainChan:
			drained = true
			timer.Reset(0)
		case <-timer.C:
			job, err := w.fetchJob()
			if err != nil {
				logError("worker.fetch", err)
				timer.Reset(10 * time.Millisecond)
			} else if job != nil {
				w.processJob(job)
				consequtiveNoJobs = 0
				timer.Reset(0)
			} else {
				if drained {
					w.doneDrainingChan <- struct{}{}
					drained = false
				}
				consequtiveNoJobs++
				idx := consequtiveNoJobs
				if idx >= int64(len(w.sleepBackoffs)) {
					idx = int64(len(w.sleepBackoffs)) - 1
				}
				timer.Reset(time.Duration(w.sleepBackoffs[idx]) * time.Millisecond)
			}
		}
	}
}

func (w *worker) fetchJob() (*Job, error) {
	// resort queues
	// NOTE: we could optimize this to only resort every second, or something.
	w.sampler.sample()
	numKeys := len(w.sampler.samples) * fetchKeysPerJobType
	var scriptArgs = make([]interface{}, 0, numKeys+1)

	for _, s := range w.sampler.samples {
		scriptArgs = append(scriptArgs, s.redisJobs, s.redisJobsInProg, s.redisJobsPaused, s.redisJobsLock, s.redisJobsLockInfo, s.redisJobsMaxConcurrency) // KEYS[1-6 * N]
	}
	scriptArgs = append(scriptArgs, w.poolID) // ARGV[1]
	conn := w.pool.Get()
	defer conn.Close()

	values, err := redis.Values(w.redisFetchScript.Do(conn, scriptArgs...))
	if err == redis.ErrNil {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	if len(values) != 3 {
		return nil, fmt.Errorf("need 3 elements back")
	}

	rawJSON, ok := values[0].([]byte)
	if !ok {
		return nil, fmt.Errorf("response msg not bytes")
	}

	dequeuedFrom, ok := values[1].([]byte)
	if !ok {
		return nil, fmt.Errorf("response queue not bytes")
	}

	inProgQueue, ok := values[2].([]byte)
	if !ok {
		return nil, fmt.Errorf("response in prog not bytes")
	}

	job, err := newJob(rawJSON, dequeuedFrom, inProgQueue)
	if err != nil {
		// The fetch script has already taken the queue's lock and moved the
		// entry to the in-progress list. Undo both, or the entry is stranded
		// and the concurrency slot is never given back.
		w.discardUndecodableJob(conn, rawJSON, dequeuedFrom, inProgQueue, err)
		return nil, fmt.Errorf("moved an undecodable entry of %s to the dead set: %v", dequeuedFrom, err)
	}

	return job, nil
}

// discardUndecodableJob finishes an entry that was fetched but cannot be
// decoded into a job: it leaves the in-progress list, the queue's lock and
// lock info are released exactly as for a finished job, and a record of it is
// added to the dead set.
func (w *worker) discardUndecodableJob(conn redis.Conn, rawJSON, dequeuedFrom, inProgQueue []byte, cause error) {
	queueKey := string(dequeuedFrom)
	jobName := strings.TrimPrefix(queueKey, redisKeyJobsPrefix(w.namespace))
	now := nowEpochSeconds()

	conn.Send("MULTI")
	conn.Send("LREM", inProgQueue, 1, rawJSON)
	conn.Send("DECR", queueKey+redisSuffixLock)
	conn.Send("HINCRBY", queueKey+redisSuffixLockInfo, w.poolID, -1)
	record, err := undecodableJob(rawJSON, cause.Error(), jobName, now).serialize()
	if err != nil {
		logError("worker.discard_undecodable_job.serialize", err)
	} else {
		conn.Send("ZADD", redisKeyDead(w.namespace), now, record)
	}
	if _, err := conn.Do("EXEC"); err != nil {
		logError("worker.discard_undecodable_job.exec", err)
	}
}

func (w *worker) processJob(job *Job) {
	if job.Unique {
		updatedJob := w.getAndDeleteUniqueJob(job)
		// This is to support the old way of doing it, where we used the job off the queue and just deleted the unique key
		// Going forward the job on the queue will always be just a placeholder, and we will be replacing it with the
		// updated job extracted here
		if updatedJob != nil {
			job = updatedJob
		}
	}
	var runErr error
	jt := w.jobTypes[job.Name]
	if jt == nil {
		runErr = fmt.Errorf("stray job: no handler")
		logError("process_job.stray", runErr)
	} else {
		w.observeStarted(job.Name, job.ID, job.Args)
		job.observer = w.observer // for Checkin
		w.contextValue.Elem().Set(reflect.Zero(w.contextType))
		runErr = runJobWithCtx(job, w.contextValue, w.middleware, jt)
		w.observeDone(job.Name, job.ID, runErr)
	}

	fate := terminateOnly
	var historyStatus string
	if runErr != nil {
		job.failed(runErr)
		fate = w.jobFate(jt, job)
		historyStatus = w.resolveHistoryStatus(jt, job)
	} else {
		historyStatus = "success"
	}
	history := recordHistory(w, job, historyStatus)
	w.removeJobFromInProgress(job, fate, history)
}

func (w *worker) getAndDeleteUniqueJob(job *Job) *Job {
	var uniqueKey string
	var err error

	if job.UniqueKey != "" {
		// The key comes from the job's JSON. Only ever read and delete a
		// unique-job key of this job in this namespace.
		if !strings.HasPrefix(job.UniqueKey, redisKeyUniqueJobPrefix(w.namespace, job.Name)) {
			logError("worker.delete_unique_job.key", fmt.Errorf("ignoring unique key of job %s (%s): it is not a unique-job key of this job", job.ID, job.Name))
			return nil
		}
		uniqueKey = job.UniqueKey
	} else { // For jobs put in queue prior to this change. In the future this can be deleted as there will always be a UniqueKey
		uniqueKey, err = redisKeyUniqueJob(w.namespace, job.Name, job.Args)
		if err != nil {
			logError("worker.delete_unique_job.key", err)
			return nil
		}
	}

	conn := w.pool.Get()
	defer conn.Close()

	rawJSON, err := redis.Bytes(conn.Do("GET", uniqueKey))
	if err != nil {
		logError("worker.delete_unique_job.get", err)
		return nil
	}

	_, err = conn.Do("DEL", uniqueKey)
	if err != nil {
		logError("worker.delete_unique_job.del", err)
		return nil
	}

	// Previous versions did not support updated arguments and just set key to 1, so in these cases we should do nothing.
	// In the future this can be deleted, as we will always be getting arguments from here
	if string(rawJSON) == "1" {
		return nil
	}

	// The job pulled off the queue was just a placeholder with no args, so replace it
	jobWithArgs, err := newJob(rawJSON, job.dequeuedFrom, job.inProgQueue)
	if err != nil {
		logError("worker.delete_unique_job.updated_job", err)
		return nil
	}
	// The in-progress list holds the bytes that were fetched, not the bytes
	// stored under the unique key, and it is by those that the entry is
	// removed when the job finishes.
	jobWithArgs.rawJSON = job.rawJSON

	return jobWithArgs
}

func (w *worker) removeJobFromInProgress(job *Job, fate terminateOp, history terminateOp) {
	conn := w.pool.Get()
	defer conn.Close()

	// Release the lock of the queue the job was fetched from, which is the
	// one the fetch script took. The name inside the job's JSON can differ
	// from it, and releasing by that name would leave this queue's lock held
	// and push the other queue's below zero.
	queueKey := string(job.dequeuedFrom)
	if queueKey == "" {
		queueKey = redisKeyJobs(w.namespace, job.Name)
	}

	conn.Send("MULTI")
	conn.Send("LREM", job.inProgQueue, 1, job.rawJSON)
	conn.Send("DECR", queueKey+redisSuffixLock)
	conn.Send("HINCRBY", queueKey+redisSuffixLockInfo, w.poolID, -1)
	fate(conn)
	history(conn)
	if _, err := conn.Do("EXEC"); err != nil {
		logError("worker.remove_job_from_in_progress.lrem", err)
	}
}

type terminateOp func(conn redis.Conn)

func terminateOnly(_ redis.Conn) { return }
func terminateAndRetry(w *worker, jt *jobType, job *Job) terminateOp {
	rawJSON, err := job.serialize()
	if err != nil {
		logError("worker.terminate_and_retry.serialize", err)
		return terminateOnly
	}
	return func(conn redis.Conn) {
		conn.Send("ZADD", redisKeyRetry(w.namespace), nowEpochSeconds()+calcJobBackoff(jt, job), rawJSON)
	}
}
func terminateAndDead(w *worker, job *Job) terminateOp {
	rawJSON, err := job.serialize()
	if err != nil {
		logError("worker.terminate_and_dead.serialize", err)
		return terminateOnly
	}
	return func(conn redis.Conn) {
		// NOTE: sidekiq limits the # of jobs: only keep jobs for 6 months, and only keep a max # of jobs
		// The max # of jobs seems really horrible. Seems like operations should be on top of it.
		// conn.Send("ZREMRANGEBYSCORE", redisKeyDead(w.namespace), "-inf", now - keepInterval)
		// conn.Send("ZREMRANGEBYRANK", redisKeyDead(w.namespace), 0, -maxJobs)

		conn.Send("ZADD", redisKeyDead(w.namespace), nowEpochSeconds(), rawJSON)
	}
}

func (w *worker) jobFate(jt *jobType, job *Job) terminateOp {
	maxRetries := calcJobMaxRetries(jt, job)

	failsRemaining := maxRetries - job.Fails
	if failsRemaining > 0 {
		return terminateAndRetry(w, jt, job)
	}

	if jt != nil && jt.SkipDead {
		return terminateOnly
	}
	return terminateAndDead(w, job)
}

func (w *worker) resolveHistoryStatus(jt *jobType, job *Job) string {
	maxRetries := calcJobMaxRetries(jt, job)
	if maxRetries-job.Fails > 0 {
		return "retry"
	}
	return "dead"
}

func recordHistory(w *worker, job *Job, status string) terminateOp {
	now := nowEpochSeconds()
	// History gets a copy of the job, so that large arguments can be left out
	// of it without touching the job being retried or dead-lettered.
	recorded := *job
	recorded.Args = historyArgs(job.Args)
	hj := &HistoryJob{
		CompletedAt: now,
		Status:      status,
		Job:         &recorded,
	}
	rawJSON, err := json.Marshal(hj)
	if err != nil {
		logError("worker.record_history.serialize", err)
		return terminateOnly
	}
	return func(conn redis.Conn) {
		conn.Send("ZADD", redisKeyHistory(w.namespace), now, rawJSON)
		conn.Send("ZADD", redisKeyHistoryByName(w.namespace, job.Name), now, rawJSON)
		conn.Send("HSET", redisKeyHistoryIndex(w.namespace), job.ID, rawJSON)
	}
}
