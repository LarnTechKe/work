# work

A fork of [gocraft/work](https://github.com/gocraft/work) — a background job processing library for Go, backed by Redis.

## What's New

This fork adds several production-grade features on top of the original gocraft/work:

- **Enhanced Retry & Backoff** — per-job retry configuration with exponential, linear, and fixed backoff strategies
- **Runtime Scheduled Tasks** — manage cron-based recurring jobs at runtime via API and Web UI (powered by `robfig/cron/v3`)
- **Modern Web UI** — rebuilt with React 19, TypeScript, Vite, and Tailwind CSS
- **Multiple Workspaces** — browse several Redis endpoints and switch database and namespace from the UI
- **Job History & Search** — track completed/failed jobs with paginated history and job ID lookup
- **Docker & CI/CD** — Dockerfile, Docker Compose, and GitHub Actions pipeline for automated builds
- **Redis URL Support** — connect using `redis://:password@host:port` URLs alongside plain `host:port`

## Features

- Fast and efficient, durable job processing backed by Redis
- Middleware on jobs for metrics, logging, etc.
- Configurable retries with backoff strategies (exponential, linear, fixed)
- Schedule jobs to run in the future
- Enqueue unique jobs (only one with a given name/arguments at a time)
- Periodically enqueue jobs on a cron schedule (manageable at runtime)
- Job history tracking with search by job ID
- Web UI to monitor workers, queues, retry/dead jobs, schedules, and history
- Switch between multiple Redis endpoints, databases, and namespaces from the Web UI
- Pause/unpause jobs and control concurrency within and across processes

## Installation

```bash
go get github.com/LarnTechKe/work
```

Requires Go 1.24+ and Redis.

## Enqueue Jobs

```go
package main

import (
	"log"

	"github.com/gomodule/redigo/redis"
	"github.com/LarnTechKe/work"
)

var redisPool = &redis.Pool{
	MaxActive: 5,
	MaxIdle:   5,
	Wait:      true,
	Dial: func() (redis.Conn, error) {
		return redis.Dial("tcp", ":6379")
	},
}

var enqueuer = work.NewEnqueuer("my_app_namespace", redisPool)

func main() {
	_, err := enqueuer.Enqueue("send_email", work.Q{"address": "test@example.com", "subject": "hello world"})
	if err != nil {
		log.Fatal(err)
	}
}
```

## Enqueue with Retry Options

Override retry behaviour per job at enqueue time:

```go
_, err := enqueuer.EnqueueWithOptions("send_webhook", work.Q{"url": "https://example.com/hook"}, work.EnqueueOptions{
	Retry: &work.RetryOptions{
		MaxRetries: 5,
		Strategy:   work.BackoffExponential, // or BackoffLinear, BackoffFixed
		BaseDelay:  3,                       // seconds
	},
})
```

## Enqueue with Delay

```go
_, err := enqueuer.EnqueueWithOptions("send_report", work.Q{"format": "pdf"}, work.EnqueueOptions{
	Delay: 5 * time.Minute,
})
```

## Process Jobs

```go
package main

import (
	"fmt"
	"os"
	"os/signal"

	"github.com/gomodule/redigo/redis"
	"github.com/LarnTechKe/work"
)

var redisPool = &redis.Pool{
	MaxActive: 5,
	MaxIdle:   5,
	Wait:      true,
	Dial: func() (redis.Conn, error) {
		return redis.Dial("tcp", ":6379")
	},
}

type Context struct {
	customerID int64
}

func main() {
	pool := work.NewWorkerPool(Context{}, 10, "my_app_namespace", redisPool)

	pool.Middleware((*Context).Log)
	pool.Job("send_email", (*Context).SendEmail)
	pool.JobWithOptions("export", work.JobOptions{Priority: 10, MaxFails: 1}, (*Context).Export)

	// Periodic jobs (cron schedule)
	pool.PeriodicallyEnqueue("0 0 * * * *", "calculate_caches") // every hour

	pool.Start()

	signalChan := make(chan os.Signal, 1)
	signal.Notify(signalChan, os.Interrupt)
	<-signalChan

	pool.Stop()
}

func (c *Context) Log(job *work.Job, next work.NextMiddlewareFunc) error {
	fmt.Println("Starting job: ", job.Name)
	return next()
}

func (c *Context) SendEmail(job *work.Job) error {
	addr := job.ArgString("address")
	if err := job.ArgError(); err != nil {
		return err
	}
	fmt.Println("Sending email to", addr)
	return nil
}

func (c *Context) Export(job *work.Job) error {
	return nil
}
```

## Backoff Strategies

| Strategy | Behaviour |
| --- | --- |
| `BackoffExponential` | Quartic polynomial with jitter (default) |
| `BackoffLinear` | `baseDelay * failCount` |
| `BackoffFixed` | Constant delay between retries |

You can also provide a custom `BackoffCalculator`:

```go
pool.JobWithOptions("custom_job", work.JobOptions{
	MaxFails: 10,
	Backoff: func(job *work.Job) int64 {
		return int64(job.Fails) * 60 // 60s per failure
	},
}, (*Context).CustomJob)
```

## Scheduled Tasks (Runtime Cron)

In addition to code-defined periodic jobs (`PeriodicallyEnqueue`), you can manage schedules at runtime via the Client API:

```go
client := work.NewClient("my_app_namespace", redisPool)

// Add a schedule
client.AddPeriodicSchedule(&work.PeriodicSchedule{
	Name:    "nightly_cleanup",
	JobName: "cleanup",
	Spec:    "0 0 0 * * *", // midnight daily
	Enabled: true,
})

// List all schedules
schedules, _ := client.PeriodicSchedules()

// Disable / enable / delete
client.DisablePeriodicSchedule("nightly_cleanup")
client.EnablePeriodicSchedule("nightly_cleanup")
client.DeletePeriodicSchedule("nightly_cleanup")
```

Schedules are stored in Redis and can also be managed via the Web UI.

### Scheduling from the Web UI

The **Schedules** page creates, edits, pauses and deletes these schedules, and the
**Enqueue a job** page adds a one-off job:

- **Pick the job from a list.** Both forms list the jobs that running worker pools
  handle. A name typed by hand is refused unless you confirm it, because a job
  no worker handles never runs.
- **Choose how often in plain terms.** Every few minutes, hourly, daily, weekly or
  a custom cron expression. The form shows the next three run times before you
  save. Cron expressions are evaluated in the time zone of the worker processes,
  which the form names; run `workwebui` in the same zone.
- **The payload is optional.** Leave it out for jobs that need no input.
- **A new schedule starts at its next tick.** Saving or enabling a schedule creates
  its upcoming jobs at once (`Client.SeedPeriodicSchedule`) instead of waiting for
  a worker pool's next pass. Pausing, deleting or editing one removes the jobs it
  had already created ahead (`Client.RemovePendingPeriodicJobs`).
- **Run now** enqueues a schedule's job once, immediately.
- **Recent runs** shows what became of each of the last ticks: ran, failed, or did
  not run at all.

A due job whose name no pool knows no longer holds back the due jobs behind it;
it waits on its own, and the **Scheduled** page marks it overdue.

## Job History

Completed and failed jobs are recorded in a history log. Query via the Client:

```go
client := work.NewClient("my_app_namespace", redisPool)

// Paginated history (page 1, 20 items per page)
jobs, count, _ := client.HistoryJobs(1, "")

// Filter by job name
jobs, count, _ = client.HistoryJobs(1, "send_email")

// Lookup by job ID
job, _ := client.HistoryJobByID("abc123")

// Total history count
total, _ := client.HistoryCount()
```

History is also accessible from the Web UI dashboard.

History is bounded. Entries older than 15 days are removed, the log keeps at most `work.MaxHistoryEntries` entries (200,000) and `work.MaxHistoryEntriesPerJob` per job name (50,000), dropping the oldest first, and a job whose arguments encode to more than `work.MaxHistoryArgsBytes` (8 KiB) is recorded with each large argument replaced by a note of its size. The job that runs, retries or is dead-lettered always keeps its full arguments. Set the variables before starting worker pools to change the limits.

## Unique Jobs

```go
enqueuer := work.NewEnqueuer("my_app_namespace", redisPool)
job, err := enqueuer.EnqueueUnique("clear_cache", work.Q{"object_id": "123"})
job, err = enqueuer.EnqueueUnique("clear_cache", work.Q{"object_id": "123"}) // job == nil (duplicate)
```

## Job Concurrency

Control how many jobs of a given type can run concurrently (across all worker pools sharing the same Redis):

```go
pool.JobWithOptions("export", work.JobOptions{MaxConcurrency: 1}, (*Context).Export) // single-threaded
```

## Run the Web UI

### From Source

```bash
go run ./cmd/workwebui -redis "redis://:password@host:6379" -ns "my_namespace" -listen ":5040"
```

**Flags:**

| Flag | Default | Description |
| --- | --- | --- |
| `-config` | — | Workspace config file (`.yaml`, `.yml`, `.json`); overrides the flags below |
| `-redis` | `:6379` | Redis address — `host:port` or `redis://:pass@host:port` |
| `-redis-password` | — | Password for `host:port` addresses (`redis://` URLs carry their own) |
| `-database` | `0` | Redis DB the UI opens on; `0` defers to a database named in the URL path (`redis://host:6379/1`) |
| `-ns` | `work` | Redis namespace the UI opens on |
| `-listen` | `:5040` | HTTP listen address |

Navigate to `http://localhost:5040/`.

### Multiple Workspaces

The UI can browse several Redis endpoints and switch between databases and
namespaces from the sidebar. List the endpoints in a config file — `db` and
`namespace` are only where the UI opens, both stay switchable at runtime:

```yaml
# workspaces.yaml
workspaces:
  - name: production
    redis: ${REDIS_PROD_URL}
    db: 0
    namespace: work

  - name: staging
    redis: staging-redis.internal:6379
    password: ${REDIS_STAGING_PASSWORD}
    db: 1

  - name: local
    redis: :6379
```

```bash
export REDIS_PROD_URL='redis://:s3cret@prod-redis.internal:6379'
export REDIS_STAGING_PASSWORD='hunter2'

go run ./cmd/workwebui -config workspaces.yaml -listen ":5040"
```

The sidebar then offers three pickers — **workspace**, **database** and
**namespace** — and every page reflects the selected context. Databases and
namespaces are discovered rather than configured: databases come from `INFO
keyspace` (shown with their key counts, so you can see which hold data), and
namespaces are found by scanning for the marker keys work itself writes
(`<ns>:known_jobs`, `<ns>:worker_pools`). The selection is remembered in the
browser across reloads.

See [`cmd/workwebui/workspaces.example.yaml`](cmd/workwebui/workspaces.example.yaml)
for a commented example.

#### Credentials

**Never write a production password into this file.** The `redis` and
`password` fields expand `${ENV_VAR}` references from the process environment
at startup, which keeps the config free of secrets and safe to commit. An unset
variable is a startup error, not a silent empty password — so a typo fails loudly
instead of connecting unauthenticated. Write a literal dollar sign as `$$`.

Inline passwords still work for local development, with two guardrails:
`workspaces.yaml` and `workspaces.yml` are in `.gitignore`, and workwebui warns
on startup if a config holding an inline credential is readable by users other
than its owner (`chmod 600` silences it).

Credentials are never exposed by the running server: `/api/contexts` and the
startup log both report addresses with the password replaced by `redacted`.

**Selecting a context from the API.** Every `/api/*` endpoint accepts the
context as headers or query parameters, so you can curl a specific one:

```bash
curl 'http://localhost:5040/api/queues' \
  -H 'X-Work-Workspace: production' -H 'X-Work-DB: 2' -H 'X-Work-Namespace: work'

curl 'http://localhost:5040/api/queues?workspace=production&db=2&ns=work'
```

Anything you omit falls back to the selected workspace's own defaults. Three
endpoints back the switcher itself:

| Endpoint | Returns |
| --- | --- |
| `GET /api/contexts` | The configured workspaces |
| `GET /api/contexts/{workspace}/databases` | Every database with its key count |
| `GET /api/contexts/{workspace}/namespaces?db=N` | Work namespaces found in that database |

**Embedding.** `webui.NewServer(namespace, pool, hostPort)` is unchanged and
still serves a single workspace. To serve several from your own program, use
`webui.NewServerWithWorkspaces([]webui.Workspace{...}, hostPort)`. A workspace
built from a caller-supplied `*redis.Pool` is pinned to that pool's database,
and the UI disables its database picker accordingly.

#### Linking to a context

The page URL accepts the same `workspace`, `db` and `ns` parameters as the API,
so a bookmark or redirect can open the UI on a specific namespace:

```
http://localhost:5040/?workspace=production&ns=billing
```

Any subset works. The link outranks the selection remembered in the browser,
and the parameters are removed from the address bar once applied.

### With Docker

The published image is `larntechgeeks/work-webui`. For a single namespace the
flags are enough:

```bash
docker run -p 5040:5040 larntechgeeks/work-webui \
  -redis "redis://:password@host:6379/1" \
  -ns "my_namespace"
```

For several workspaces, mount a config file and pass its credentials as
environment variables:

```bash
docker run -p 5040:5040 \
  -e REDIS_URL='redis://:password@host:6379/1' \
  -v "$PWD/workspaces.yaml:/etc/workwebui/workspaces.yaml:ro" \
  larntechgeeks/work-webui -config /etc/workwebui/workspaces.yaml
```

### With Docker Compose

[`deploy/docker`](deploy/docker) holds a ready-to-edit setup:

```bash
cd deploy/docker
cp workspaces.example.yaml workspaces.yaml   # list your Redis endpoints
cp .env.example .env                         # credentials, read as ${VAR}
docker compose up -d                         # http://localhost:5040
```

Add `--profile demo` to start a throwaway Redis alongside (set
`REDIS_URL=redis://redis:6379` in `.env`), or `--build` to run your working
copy instead of the published image. The root
[docker-compose.yml](docker-compose.yml) remains as the single-namespace,
flags-only variant.

### On Kubernetes

[`deploy/k8s`](deploy/k8s) is a kustomize base: a Deployment, a ClusterIP
Service, and a ConfigMap generated from the workspace list.

```bash
# 1. Credentials. Every key becomes an env var the config can reference.
kubectl create secret generic workwebui-redis \
  --from-literal=REDIS_URL='redis://:password@redis.internal:6379/1'

# 2. Edit deploy/k8s/workspaces.example.yaml, then:
kubectl apply -k deploy/k8s

# 3. Open it
kubectl port-forward svc/workwebui 5040:80
```

Adding a workspace is an edit to that file and another `kubectl apply -k`; the
ConfigMap name carries a content hash, so the Deployment rolls on its own. A
namespace on an endpoint that is already listed needs no change at all, since
the UI discovers it.

The UI has no login of its own and can retry and delete jobs. Keep the Service
internal and put any Ingress behind authentication.

## Redis Cluster

If using Redis Cluster, use [Hash Tags](https://redis.io/topics/cluster-spec#keys-hash-tags) to force keys onto a single node:

```go
pool := work.NewWorkerPool(Context{}, 10, "{my_app_namespace}", redisPool)
```

This is not needed for Redis Sentinel deployments.

## Design and Concepts

### Enqueueing

Jobs are serialized to JSON and added to a Redis list (LPUSH). Each job name gets its own queue automatically.

### Scheduling Algorithm

Each queue has a priority (1–100000). Workers pick queues probabilistically based on relative priority. Empty queues are skipped.

### Processing a Job

1. A Lua script atomically moves a job from its queue to an in-progress queue (checking pause state and concurrency limits)
2. The worker runs the job
3. On success, the job is removed from in-progress and recorded in history
4. On failure, it's either retried (with backoff) or moved to the dead queue

### Retry & Dead Jobs

Failed jobs go to a retry z-set (scored by when to retry). After exhausting retries, they move to the dead queue. Both can be managed via the Web UI or Client API.

### The Reaper

If a process crashes, its in-progress jobs are recovered by the reaper, which monitors heartbeats and requeues orphaned work.

### Job History

Completed and failed jobs are recorded in Redis with three data structures: a main z-set (sorted by timestamp), per-name z-sets (for filtering), and an ID hash (for direct lookup). History is automatically cleaned up after 15 days.

## CI/CD

The repository includes a GitHub Actions workflow (`.github/workflows/webui.yml`) that:

1. Builds and tests the Go code
2. Builds the Docker image (frontend + backend)
3. Pushes to Docker Hub with a timestamped tag and `latest`
4. Creates a GitHub release

Required secrets: `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN`.

## License

MIT. See [LICENSE](LICENSE).

`workwebui` bundles third-party Go modules, npm packages and fonts. Their
licences are reproduced in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES), which is
also embedded in the binary (served at `/THIRD_PARTY_NOTICES.txt`) and copied
into the Docker image under `/usr/share/licenses/workwebui/`. Regenerate it
after changing `go.mod` or `webui/frontend/package.json`:

```bash
node scripts/third-party-notices.mjs
```
