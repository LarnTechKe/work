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

	// scanOffset is how many due entries the next call skips. It is only
	// non-zero while more than requeueScanLimit due entries that this pool
	// does not handle sit in front of the rest of the set.
	scanOffset int

	stopChan         chan struct{}
	doneStoppingChan chan struct{}

	drainChan        chan struct{}
	doneDrainingChan chan struct{}
}

func newRequeuer(namespace string, pool *redis.Pool, requeueKey string, jobNames []string) *requeuer {
	args := make([]interface{}, 0, len(jobNames)+2+2)
	args = append(args, requeueKey)              // KEY[1]
	args = append(args, redisKeyDead(namespace)) // KEY[2]
	for _, jobName := range jobNames {
		args = append(args, redisKeyJobs(namespace, jobName)) // KEY[3, 4, ...]
	}
	args = append(args, redisKeyJobsPrefix(namespace)) // ARGV[1]
	args = append(args, 0)                             // ARGV[2] -- NOTE: We're going to change this one on every call
	args = append(args, 0)                             // ARGV[3] -- scan offset, also changed on every call
	args = append(args, requeueScanLimit)              // ARGV[4]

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
			for r.process() {
			}
			r.doneDrainingChan <- struct{}{}
		case <-ticker.C:
			for r.process() {
			}
		}
	}
}

func (r *requeuer) process() bool {
	conn := r.pool.Get()
	defer conn.Close()

	n := len(r.redisRequeueArgs)
	r.redisRequeueArgs[n-3] = nowEpochSeconds()
	r.redisRequeueArgs[n-2] = r.scanOffset

	res, err := redis.String(r.redisRequeueScript.Do(conn, r.redisRequeueArgs...))
	if err == redis.ErrNil {
		r.scanOffset = 0
		return false
	} else if err != nil {
		r.scanOffset = 0
		logError("requeuer.process", err)
		return false
	}

	switch res {
	case "ok":
		// One entry moved; there may be more behind it.
		return true
	case "more":
		// Everything inspected belongs to other worker pools and more is due.
		// Look further into the set on the next tick rather than now, so a
		// large backlog of foreign jobs is not rescanned in a tight loop.
		r.scanOffset += requeueScanLimit
		return false
	default:
		// "skip": the remaining due jobs belong to other worker pools; leave
		// them in the set and start from the front again next time.
		r.scanOffset = 0
		return false
	}
}
