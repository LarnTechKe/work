package work

import (
	"bytes"
	"encoding/json"
	"fmt"
)

func redisNamespacePrefix(namespace string) string {
	l := len(namespace)
	if (l > 0) && (namespace[l-1] != ':') {
		namespace = namespace + ":"
	}
	return namespace
}

func redisKeyKnownJobs(namespace string) string {
	return redisNamespacePrefix(namespace) + "known_jobs"
}

// returns "<namespace>:jobs:"
// so that we can just append the job name and be good to go
func redisKeyJobsPrefix(namespace string) string {
	return redisNamespacePrefix(namespace) + "jobs:"
}

func redisKeyJobs(namespace, jobName string) string {
	return redisKeyJobsPrefix(namespace) + jobName
}

// Suffixes appended to a queue key ("<namespace>:jobs:<name>") to form the
// queue's control keys. A job name ending in one of them would address another
// queue's control key, so ValidateJobName rejects such names: add any new
// suffix here and to reservedJobNameSuffixes.
const (
	redisSuffixInProgress     = ":inprogress"
	redisSuffixPaused         = ":paused"
	redisSuffixLock           = ":lock"
	redisSuffixLockInfo       = ":lock_info"
	redisSuffixMaxConcurrency = ":max_concurrency"
)

// redisHistoryIndexName is the key segment of the history index hash, which
// shares the "<namespace>:history:" prefix with the per-job history sets.
const redisHistoryIndexName = "index"

func redisKeyJobsInProgress(namespace, poolID, jobName string) string {
	return redisKeyJobs(namespace, jobName) + ":" + poolID + redisSuffixInProgress
}

func redisKeyRetry(namespace string) string {
	return redisNamespacePrefix(namespace) + "retry"
}

func redisKeyDead(namespace string) string {
	return redisNamespacePrefix(namespace) + "dead"
}

func redisKeyScheduled(namespace string) string {
	return redisNamespacePrefix(namespace) + "scheduled"
}

func redisKeyWorkerObservation(namespace, workerID string) string {
	return redisNamespacePrefix(namespace) + "worker:" + workerID
}

func redisKeyWorkerPools(namespace string) string {
	return redisNamespacePrefix(namespace) + "worker_pools"
}

func redisKeyHeartbeat(namespace, workerPoolID string) string {
	return redisNamespacePrefix(namespace) + "worker_pools:" + workerPoolID
}

func redisKeyJobsPaused(namespace, jobName string) string {
	return redisKeyJobs(namespace, jobName) + redisSuffixPaused
}

func redisKeyJobsLock(namespace, jobName string) string {
	return redisKeyJobs(namespace, jobName) + redisSuffixLock
}

func redisKeyJobsLockInfo(namespace, jobName string) string {
	return redisKeyJobs(namespace, jobName) + redisSuffixLockInfo
}

func redisKeyJobsConcurrency(namespace, jobName string) string {
	return redisKeyJobs(namespace, jobName) + redisSuffixMaxConcurrency
}

// redisKeyUniqueJobPrefix returns "<namespace>:unique:<jobName>:", the prefix
// of every unique-job key of that job.
func redisKeyUniqueJobPrefix(namespace, jobName string) string {
	return redisNamespacePrefix(namespace) + "unique:" + jobName + ":"
}

func redisKeyUniqueJob(namespace, jobName string, args map[string]interface{}) (string, error) {
	var buf bytes.Buffer

	buf.WriteString(redisKeyUniqueJobPrefix(namespace, jobName))

	if args != nil {
		err := json.NewEncoder(&buf).Encode(args)
		if err != nil {
			return "", err
		}
	}

	return buf.String(), nil
}

func redisKeyLastPeriodicEnqueue(namespace string) string {
	return redisNamespacePrefix(namespace) + "last_periodic_enqueue"
}

func redisKeyPeriodicSchedules(namespace string) string {
	return redisNamespacePrefix(namespace) + "periodic_schedules"
}

func redisKeyHistory(namespace string) string {
	return redisNamespacePrefix(namespace) + "history"
}

func redisKeyHistoryByName(namespace, jobName string) string {
	return redisNamespacePrefix(namespace) + "history:" + jobName
}

func redisKeyHistoryIndex(namespace string) string {
	return redisNamespacePrefix(namespace) + "history:" + redisHistoryIndexName
}

// Used to fetch the next job to run
//
// KEYS[1] = the 1st job queue we want to try, eg, "work:jobs:emails"
// KEYS[2] = the 1st job queue's in prog queue, eg, "work:jobs:emails:97c84119d13cb54119a38743:inprogress"
// KEYS[3] = the 2nd job queue...
// KEYS[4] = the 2nd job queue's in prog queue...
// ...
// KEYS[N] = the last job queue...
// KEYS[N+1] = the last job queue's in prog queue...
// ARGV[1] = job queue's workerPoolID
var redisLuaFetchJob = fmt.Sprintf(`
local function acquireLock(lockKey, lockInfoKey, workerPoolID)
  redis.call('incr', lockKey)
  redis.call('hincrby', lockInfoKey, workerPoolID, 1)
end

local function haveJobs(jobQueue)
  return redis.call('llen', jobQueue) > 0
end

local function isPaused(pauseKey)
  return redis.call('get', pauseKey)
end

local function canRun(lockKey, maxConcurrency)
  local activeJobs = tonumber(redis.call('get', lockKey))
  if (not maxConcurrency or maxConcurrency == 0) or (not activeJobs or activeJobs < maxConcurrency) then
    -- default case: maxConcurrency not defined or set to 0 means no cap on concurrent jobs OR
    -- maxConcurrency set, but lock does not yet exist OR
    -- maxConcurrency set, lock is set, but not yet at max concurrency
    return true
  else
    -- we are at max capacity for running jobs
    return false
  end
end

local res, jobQueue, inProgQueue, pauseKey, lockKey, maxConcurrency, workerPoolID, concurrencyKey, lockInfoKey
local keylen = #KEYS
workerPoolID = ARGV[1]

for i=1,keylen,%d do
  jobQueue = KEYS[i]
  inProgQueue = KEYS[i+1]
  pauseKey = KEYS[i+2]
  lockKey = KEYS[i+3]
  lockInfoKey = KEYS[i+4]
  concurrencyKey = KEYS[i+5]

  maxConcurrency = tonumber(redis.call('get', concurrencyKey))

  if haveJobs(jobQueue) and not isPaused(pauseKey) and canRun(lockKey, maxConcurrency) then
    acquireLock(lockKey, lockInfoKey, workerPoolID)
    res = redis.call('rpoplpush', jobQueue, inProgQueue)
    return {res, jobQueue, inProgQueue}
  end
end
return nil`, fetchKeysPerJobType)

// Used by the reaper to re-enqueue jobs that were in progress
//
// KEYS[1] = the 1st job's in progress queue
// KEYS[2] = the 1st job's job queue
// KEYS[3] = the 2nd job's in progress queue
// KEYS[4] = the 2nd job's job queue
// ...
// KEYS[N] = the last job's in progress queue
// KEYS[N+1] = the last job's job queue
// ARGV[1] = workerPoolID for job queue
var redisLuaReenqueueJob = fmt.Sprintf(`
local function releaseLock(lockKey, lockInfoKey, workerPoolID)
  redis.call('decr', lockKey)
  redis.call('hincrby', lockInfoKey, workerPoolID, -1)
end

local keylen = #KEYS
local res, jobQueue, inProgQueue, workerPoolID, lockKey, lockInfoKey
workerPoolID = ARGV[1]

for i=1,keylen,%d do
  inProgQueue = KEYS[i]
  jobQueue = KEYS[i+1]
  lockKey = KEYS[i+2]
  lockInfoKey = KEYS[i+3]
  res = redis.call('rpoplpush', inProgQueue, jobQueue)
  if res then
    releaseLock(lockKey, lockInfoKey, workerPoolID)
    return {res, inProgQueue, jobQueue}
  end
end
return nil`, requeueKeysPerJob)

// Used by the reaper to clean up stale locks
//
// KEYS[1] = the 1st job's lock
// KEYS[2] = the 1st job's lock info hash
// KEYS[3] = the 2nd job's lock
// KEYS[4] = the 2nd job's lock info hash
// ...
// KEYS[N] = the last job's lock
// KEYS[N+1] = the last job's lock info haash
// ARGV[1] = the dead worker pool id
var redisLuaReapStaleLocks = `
local keylen = #KEYS
local lock, lockInfo, deadLockCount
local deadPoolID = ARGV[1]

for i=1,keylen,2 do
  lock = KEYS[i]
  lockInfo = KEYS[i+1]
  deadLockCount = tonumber(redis.call('hget', lockInfo, deadPoolID))

  if deadLockCount then
    redis.call('decrby', lock, deadLockCount)
    redis.call('hdel', lockInfo, deadPoolID)

    if tonumber(redis.call('get', lock)) < 0 then
      redis.call('set', lock, 0)
    end
  end
end
return nil
`

// redisLuaUndecodableRecord defines undecodableRecord(raw, reason, now), which
// builds the dead-set entry that stands in for a member no job can be decoded
// from. The entry is a small, well-formed job. The member is carried hex
// encoded, never as is: in full under raw_hex when it is at most
// undecodableRawCap bytes, so the original can be recovered (see
// UndecodableJobRaw), otherwise as a short prefix under raw_prefix_hex. Its ID
// is the member's SHA-1, and its name contains a space so that it can never be
// the name of a real queue. Keep in sync with undecodableJob in validate.go.
const redisLuaUndecodableRecord = `
local function toHex(s)
  return (string.gsub(s, '.', function(c)
    return string.format('%02x', string.byte(c))
  end))
end

local function undecodableRecord(raw, reason, now)
  local sha = redis.sha1hex(raw)
  local args = {undecodable = true, raw_size = string.len(raw), raw_sha1 = sha}
  if string.len(raw) <= ` + undecodableRawCapLua + ` then
    args['raw_hex'] = toHex(raw)
  else
    args['raw_prefix_hex'] = toHex(string.sub(raw, 1, ` + undecodablePrefixBytesLua + `))
  end
  return cjson.encode({
    name = '` + UndecodableJobName + `',
    id = sha,
    t = now,
    fails = 1,
    failed_at = now,
    err = 'undecodable job: ' .. string.sub(tostring(reason), 1, 200),
    args = args
  })
end
`

// Bounds on one call of the requeue script, which blocks Redis while it runs:
// it inspects at most requeueScanLimit due entries and at most
// requeueScanBytes bytes of them (but always at least one entry), reading
// them from the set at most requeueScanBatch at a time.
const (
	requeueScanBatch = 100
	requeueScanLimit = 2000
	requeueScanBytes = 2 << 20
)

// KEYS[1] = zset of jobs (retry or scheduled), eg work:retry
// KEYS[2] = zset of dead, eg work:dead. Entries no job can be decoded from are moved here.
// KEYS[3...] = known job queues, eg ["work:jobs:create_watch", "work:jobs:send_email", ...]
// ARGV[1] = jobs prefix, eg, "work:jobs:". We'll take that and append the job name from the JSON object in order to queue up a job
// ARGV[2] = current time in epoch seconds
// ARGV[3] = how many due entries to skip before looking (optional, default 0)
// ARGV[4] = how many due entries to inspect at most (optional)
// ARGV[5] = how many bytes of due entries to inspect at most (optional)
//
// Every due entry inspected is either moved (to its queue if this pool knows
// the job, to dead if no job can be decoded from it) or left where it is. A
// job this pool does not know is left: pools with different job sets share a
// namespace, so it may belong to another pool.
//
// Returns nil when nothing is due, otherwise {status, next}:
//   - 'ok': at least one entry was moved, and the call stopped at a limit
//     before the end of the due entries; call again with ARGV[3] = next
//   - 'more': a limit was reached, nothing was moved, and more is due; call
//     again with ARGV[3] = next
//   - 'skip': the end of the due entries was reached; whatever is left
//     belongs to other pools. next is 0.
//
// next counts the inspected entries that were left in place, so the following
// call resumes exactly behind them instead of decoding them again.
var redisLuaZremLpushCmd = redisLuaUndecodableRecord + fmt.Sprintf(`
local known = {}
for i = 3, #KEYS do
  known[KEYS[i]] = true
end

local now = tonumber(ARGV[2])
local offset = tonumber(ARGV[3]) or 0
local maxEntries = tonumber(ARGV[4]) or %d
local maxBytes = tonumber(ARGV[5]) or %d
local maxBatch = %d

local pos = offset      -- due entries in front of the next one to inspect
local inspected = 0
local bytes = 0
local moved = 0
-- The size of the entries is unknown until they are read, so start with a
-- small batch and size the following ones by what has been seen.
local batch = 4
local res, ok, j, queue, encoded

while true do
  res = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[2], 'LIMIT', pos, batch)
  if #res == 0 then
    if offset == 0 and inspected == 0 then
      return nil
    end
    return {'skip', 0}
  end
  for _,raw in ipairs(res) do
    if inspected > 0 and (inspected >= maxEntries or bytes + string.len(raw) > maxBytes) then
      if moved > 0 then
        return {'ok', pos}
      end
      return {'more', pos}
    end
    inspected = inspected + 1
    bytes = bytes + string.len(raw)

    ok, j = pcall(cjson.decode, raw)
    if ok and (type(j) ~= 'table' or type(j['name']) ~= 'string') then
      ok = false
      j = 'not a job object'
    end
    if not ok then
      -- No pool can ever run this entry, and left in place it would be
      -- decoded again on every pass.
      redis.call('zrem', KEYS[1], raw)
      redis.call('zadd', KEYS[2], now, undecodableRecord(raw, j, now))
      moved = moved + 1
    else
      queue = ARGV[1] .. j['name']
      if known[queue] then
        j['t'] = now
        ok, encoded = pcall(cjson.encode, j)
        redis.call('zrem', KEYS[1], raw)
        if ok then
          redis.call('lpush', queue, encoded)
        else
          redis.call('zadd', KEYS[2], now, undecodableRecord(raw, encoded, now))
        end
        moved = moved + 1
      else
        pos = pos + 1
      end
    end
  end
  if #res < batch then
    return {'skip', 0}
  end
  batch = math.floor((maxBytes - bytes) / (bytes / inspected + 1))
  if batch < 1 then
    batch = 1
  elseif batch > maxBatch then
    batch = maxBatch
  end
end
`, requeueScanLimit, requeueScanBytes, requeueScanBatch)

// KEYS[1] = zset of (dead|scheduled|retry), eg, work:dead
// ARGV[1] = died at. The z rank of the job.
// ARGV[2] = job ID to delete. A member also matches when this is the SHA-1 of its bytes, which is the ID the client lists a member under when no job can be decoded from it.
// Returns:
// - number of jobs deleted (typically 1 or 0)
// - job bytes (last job only)
var redisLuaDeleteSingleCmd = `
local jobs, i, ok, j, deletedCount, jobBytes
jobs = redis.call('zrangebyscore', KEYS[1], ARGV[1], ARGV[1])
local jobCount = #jobs
jobBytes = ''
deletedCount = 0
for i=1,jobCount do
  ok, j = pcall(cjson.decode, jobs[i])
  if (ok and type(j) == 'table' and j['id'] == ARGV[2]) or redis.sha1hex(jobs[i]) == ARGV[2] then
    redis.call('zrem', KEYS[1], jobs[i])
    deletedCount = deletedCount + 1
    jobBytes = jobs[i]
  end
end
return {deletedCount, jobBytes}
`

// KEYS[1] = zset of dead jobs, eg, work:dead
// KEYS[2...] = known job queues, eg ["work:jobs:create_watch", "work:jobs:send_email", ...]
// ARGV[1] = jobs prefix, eg, "work:jobs:". We'll take that and append the job name from the JSON object in order to queue up a job
// ARGV[2] = current time in epoch seconds
// ARGV[3] = died at. The z rank of the job.
// ARGV[4] = job ID to requeue
// Returns: number of jobs requeued (typically 1 or 0)
var redisLuaRequeueSingleDeadCmd = `
local jobs, i, ok, j, queue, found, requeuedCount, encoded
jobs = redis.call('zrangebyscore', KEYS[1], ARGV[3], ARGV[3])
local jobCount = #jobs
requeuedCount = 0
for i=1,jobCount do
  -- A member no job can be decoded from is skipped: it cannot be run.
  ok, j = pcall(cjson.decode, jobs[i])
  if ok and type(j) == 'table' and j['id'] == ARGV[4] then
    queue = ARGV[1] .. (type(j['name']) == 'string' and j['name'] or '')
    found = false
    for _,v in pairs(KEYS) do
      if v == queue then
        found = true
        break
      end
    end
    if found then
      j['t'] = tonumber(ARGV[2])
      j['fails'] = nil
      j['failed_at'] = nil
      j['err'] = nil
    else
      j['err'] = 'unknown job when requeueing'
      j['failed_at'] = tonumber(ARGV[2])
    end
    -- Encode before removing anything: a member that decodes but cannot be
    -- encoded again (a number like 1e999) stays where it is.
    ok, encoded = pcall(cjson.encode, j)
    if ok then
      redis.call('zrem', KEYS[1], jobs[i])
      if found then
        redis.call('lpush', queue, encoded)
        requeuedCount = requeuedCount + 1
      else
        redis.call('zadd', KEYS[1], ARGV[2] + 5, encoded)
      end
    end
  end
end
return requeuedCount
`

// KEYS[1] = zset of dead jobs, eg work:dead
// KEYS[2...] = known job queues, eg ["work:jobs:create_watch", "work:jobs:send_email", ...]
// ARGV[1] = jobs prefix, eg, "work:jobs:". We'll take that and append the job name from the JSON object in order to queue up a job
// ARGV[2] = current time in epoch seconds
// ARGV[3] = max number of jobs to requeue
// Returns: number of jobs requeued
var redisLuaRequeueAllDeadCmd = `
local jobs, i, ok, j, queue, found, requeuedCount, encoded
jobs = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[2], 'LIMIT', 0, ARGV[3])
local jobCount = #jobs
requeuedCount = 0
for i=1,jobCount do
  -- A member no job can be decoded from is skipped and stays where it is.
  ok, j = pcall(cjson.decode, jobs[i])
  if ok and type(j) == 'table' then
    queue = ARGV[1] .. (type(j['name']) == 'string' and j['name'] or '')
    found = false
    for _,v in pairs(KEYS) do
      if v == queue then
        found = true
        break
      end
    end
    if found then
      j['t'] = tonumber(ARGV[2])
      j['fails'] = nil
      j['failed_at'] = nil
      j['err'] = nil
    else
      j['err'] = 'unknown job when requeueing'
      j['failed_at'] = tonumber(ARGV[2])
    end
    -- Encode before removing anything: a member that decodes but cannot be
    -- encoded again (a number like 1e999) stays where it is.
    ok, encoded = pcall(cjson.encode, j)
    if ok then
      redis.call('zrem', KEYS[1], jobs[i])
      if found then
        redis.call('lpush', queue, encoded)
        requeuedCount = requeuedCount + 1
      else
        redis.call('zadd', KEYS[1], ARGV[2] + 5, encoded)
      end
    end
  end
end
return requeuedCount
`

// KEYS[1] = job queue to push onto
// KEYS[2] = Unique job's key. Test for existence and set if we push.
// ARGV[1] = job
// ARGV[2] = updated job or just a 1 if arguments don't update
var redisLuaEnqueueUnique = `
if redis.call('set', KEYS[2], ARGV[2], 'NX', 'EX', '86400') then
  redis.call('lpush', KEYS[1], ARGV[1])
  return 'ok'
else
  redis.call('set', KEYS[2], ARGV[2], 'EX', '86400')
end
return 'dup'
`

// KEYS[1] = scheduled job queue
// KEYS[2] = Unique job's key. Test for existence and set if we push.
// ARGV[1] = job
// ARGV[2] = updated job or just a 1 if arguments don't update
// ARGV[3] = epoch seconds for job to be run at
var redisLuaEnqueueUniqueIn = `
if redis.call('set', KEYS[2], ARGV[2], 'NX', 'EX', '86400') then
  redis.call('zadd', KEYS[1], ARGV[3], ARGV[1])
  return 'ok'
else
  redis.call('set', KEYS[2], ARGV[2], 'EX', '86400')
end
return 'dup'
`
