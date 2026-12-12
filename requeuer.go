package work

import (
	"time"

	"github.com/gomodule/redigo/redis"
)

type requeuer struct {
	namespace string
	pool      *redis.Pool

	redisRequeueScript *redis.Script
	redisRequeueArgs   []interface{}

	// scanOffset is how many due entries the next call skips: the entries
	// the previous call inspected and left for other pools. It is only
	// non-zero while a scan of the due entries is under way; each scan ends
	// at the end of the set, and the next one starts from the front. Other
	// pools remove entries in the meantime, so a resumed scan can step over
	// a few entries; the next scan picks them up.
	scanOffset int

	stopChan         chan struct{}
	doneStoppingChan chan struct{}

	drainChan        chan struct{}
	doneDrainingChan chan struct{}
}

func newRequeuer(namespace string, pool *redis.Pool, requeueKey string, jobNames []string) *requeuer {
	args := make([]interface{}, 0, len(jobNames)+2+5)
	args = append(args, requeueKey)              // KEY[1]
	args = append(args, redisKeyDead(namespace)) // KEY[2]
	for _, jobName := range jobNames {
		args = append(args, redisKeyJobs(namespace, jobName)) // KEY[3, 4, ...]
	}
	args = append(args, redisKeyJobsPrefix(namespace)) // ARGV[1]
	args = append(args, 0)                             // ARGV[2] -- NOTE: We're going to change this one on every call
	args = append(args, 0)                             // ARGV[3] -- scan offset, also changed on every call
	args = append(args, requeueScanLimit)              // ARGV[4]
	args = append(args, requeueScanBytes)              // ARGV[5]

	return &requeuer{
		namespace: namespace,
		pool:      pool,

		redisRequeueScript: redis.NewScript(len(jobNames)+2, redisLuaZremLpushCmd),
		redisRequeueArgs:   args,

		stopChan:         make(chan struct{}),
		doneStoppingChan: make(chan struct{}),

		drainChan:        make(chan struct{}),
		doneDrainingChan: make(chan struct{}),
	}
}

func (r *requeuer) start() {
	go r.loop()
}

func (r *requeuer) stop() {
	r.stopChan <- struct{}{}
	<-r.doneStoppingChan
}

func (r *requeuer) drain() {
	r.drainChan <- struct{}{}
	<-r.doneDrainingChan
}

func (r *requeuer) loop() {
	// Just do this simple thing for now.
	// If we have 100 processes all running requeuers,
	// there's probably too much hitting redis.
	// So later on we'l have to implement exponential backoff
	ticker := time.NewTicker(1000 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.stopChan:
			r.doneStoppingChan <- struct{}{}
			return
		case <-r.drainChan:
			// Draining goes through the whole set, however much of it
			// belongs to other pools.
			for r.process() != requeueDone {
			}
			r.doneDrainingChan <- struct{}{}
		case <-ticker.C:
			// Carry on while jobs are being moved. When a call found nothing
			// but other pools' jobs, wait for the next tick before looking
			// further, so a large backlog of them is not scanned in a tight
			// loop.
			for r.process() == requeueMoved {
			}
		}
	}
}

// requeueStatus is the outcome of one call of the requeue script.
type requeueStatus int

const (
	// requeueDone: nothing (more) is due for this pool.
	requeueDone requeueStatus = iota
	// requeueMoved: entries were moved and the call stopped at a limit.
	requeueMoved
	// requeueMore: the call stopped at a limit without moving anything.
	requeueMore
)

func (r *requeuer) process() requeueStatus {
	conn := r.pool.Get()
	defer conn.Close()

	n := len(r.redisRequeueArgs)
	r.redisRequeueArgs[n-4] = nowEpochSeconds()
	r.redisRequeueArgs[n-3] = r.scanOffset

	// The next call starts from the front unless the script says otherwise.
	r.scanOffset = 0

	res, err := redis.Values(r.redisRequeueScript.Do(conn, r.redisRequeueArgs...))
	if err == redis.ErrNil {
		return requeueDone
	} else if err != nil {
		logError("requeuer.process", err)
		return requeueDone
	}

	var status string
	var next int
	if _, err := redis.Scan(res, &status, &next); err != nil {
		logError("requeuer.process", err)
		return requeueDone
	}

	switch status {
	case "ok":
		r.scanOffset = next
		return requeueMoved
	case "more":
		r.scanOffset = next
		return requeueMore
	default:
		// "skip": the end of the due entries; what is left belongs to other
		// worker pools and stays in the set.
		return requeueDone
	}
}
