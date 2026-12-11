import { Link } from 'react-router-dom'
import {
  ArrowsClockwise,
  CalendarDots,
  ClockCounterClockwise,
  Cpu,
  HardDrives,
  Skull,
  Stack,
  Timer,
  Tray,
} from '@phosphor-icons/react'
import { useDashboard, useQueues, useWorkerPools } from '../hooks/useApi'
import { formatDuration, plural, timeAgo } from '../lib/format'
import PageHeader from './ui/PageHeader'
import StatTile from './ui/StatTile'
import Pill from './ui/Pill'
import Button from './ui/Button'
import EmptyState, { ErrorState } from './ui/EmptyState'
import { TileSkeleton } from './ui/Skeleton'

// A pool writes its heartbeat every 5 seconds; this long without one means it is gone or stuck.
const STALE_AFTER_SECONDS = 30

export default function Dashboard() {
  const { data, isLoading, error, refetch } = useDashboard()
  const queues = useQueues()
  const pools = useWorkerPools()

  if (isLoading) {
    return (
      <div className="page-wide">
        <PageHeader title="Dashboard" description="What is queued, running and failing." />
        <div className="space-y-4">
          <div className="skeleton h-36 rounded-3xl" />
          <TileSkeleton />
        </div>
      </div>
    )
  }

  if (error || !data) {
    return (
      <div className="page-wide">
        <PageHeader title="Dashboard" description="What is queued, running and failing." />
        <ErrorState error={error} onRetry={() => refetch()} />
      </div>
    )
  }

  const dead = data.dead.count
  const retrying = data.retry.count
  // Dead jobs need a person; retries are worth knowing about but resolve on their own.
  const headline =
    dead > 0
      ? `${dead.toLocaleString()} Dead ${dead === 1 ? 'Job' : 'Jobs'}`
      : retrying > 0
        ? `${retrying.toLocaleString()} ${retrying === 1 ? 'Job' : 'Jobs'} Retrying`
        : 'All Clear'
  const busiest = [...(queues.data ?? [])].sort((a, b) => b.count - a.count).slice(0, 5)
  const now = Date.now() / 1000

  return (
    <div className="page-wide">
      <PageHeader title="Dashboard" description="What is queued, running and failing." />

      <div className="space-y-6">
        <section
          className="flex flex-wrap items-end justify-between gap-4 rounded-3xl bg-kPrimary p-5 text-white dark:bg-anchor dark:text-kPrimary sm:p-6"
          aria-live="polite"
        >
          <div>
            <p className="text-sm text-white/60 dark:text-kPrimary/55">{dead > 0 ? 'Needs attention' : 'Right now'}</p>
            <p className="mt-1 text-[clamp(30px,9vw,40px)] font-bold leading-tight">{headline}</p>
            <p className="mt-1 text-sm text-white/60 dark:text-kPrimary/55">
              <Link to="/queues" className="underline">
                {data.queues.jobs.toLocaleString()} queued
              </Link>
              ,{' '}
              <Link to="/dead" className="underline">
                {dead.toLocaleString()} dead
              </Link>
              ,{' '}
              <Link to="/processes" className="underline">
                {data.workers.active} of {plural(data.workers.total, 'worker')} busy
              </Link>
              .
            </p>
          </div>
          {dead > 0 && (
            <Button to="/dead" variant="accent" className="dark:!bg-kPrimary dark:!text-white">
              Review dead jobs
            </Button>
          )}
        </section>

        <section>
          <h2 className="group-label">Jobs</h2>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-3 lg:grid-cols-5">
            <StatTile
              to="/queues"
              label="Queued"
              value={data.queues.jobs.toLocaleString()}
              detail={`Across ${plural(data.queues.total, 'queue')}`}
              icon={Stack}
            />
            <StatTile
              to="/scheduled"
              label="Scheduled"
              value={data.scheduled.count.toLocaleString()}
              detail="Waiting for their time"
              icon={Timer}
            />
            <StatTile
              to="/retry"
              label="Retrying"
              value={retrying.toLocaleString()}
              detail="Failed, will run again"
              icon={ArrowsClockwise}
              tone={retrying > 0 ? 'warning' : 'neutral'}
            />
            <StatTile
              to="/dead"
              label="Dead"
              value={dead.toLocaleString()}
              detail="Out of retries"
              icon={Skull}
              tone={dead > 0 ? 'error' : 'neutral'}
            />
            <StatTile
              to="/history"
              label="History"
              value={data.history.count.toLocaleString()}
              detail="Kept for 15 days"
              icon={ClockCounterClockwise}
            />
          </div>
        </section>

        <section>
          <h2 className="group-label">System</h2>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
            <StatTile
              to="/processes"
              label="Worker Pools"
              value={data.workers.pools.toLocaleString()}
              detail={`${plural(data.workers.total, 'worker')} in total`}
              icon={HardDrives}
            />
            <StatTile
              to="/processes"
              label="Busy Workers"
              value={`${data.workers.active} / ${data.workers.total}`}
              detail={data.workers.total > 0 ? `${Math.round((data.workers.active / data.workers.total) * 100)}% in use` : 'No workers online'}
              icon={Cpu}
              tone={data.workers.total === 0 ? 'warning' : 'neutral'}
            />
            <StatTile
              to="/schedules"
              label="Schedules"
              value={data.schedules.count.toLocaleString()}
              detail="Recurring jobs"
              icon={CalendarDots}
            />
          </div>
        </section>

        <div className="grid gap-6 md:grid-cols-2 md:gap-3">
          <section>
            <h2 className="group-label">Busiest Queues</h2>
            {busiest.length > 0 ? (
              <div className="panel">
                {busiest.map((q) => (
                  <Link key={q.job_name} to="/queues" className="row-link !py-3">
                    <span className="min-w-0 flex-1 truncate text-sm font-medium">{q.job_name}</span>
                    {q.latency > 0 && (
                      <span className="shrink-0 text-xs text-gray-500 dark:text-neutral-400">
                        {formatDuration(q.latency)} wait
                      </span>
                    )}
                    <span className="w-14 shrink-0 text-right text-sm font-semibold">{q.count.toLocaleString()}</span>
                  </Link>
                ))}
              </div>
            ) : (
              <EmptyState icon={Tray} title="No Queues Yet" text="A queue appears here once a job is enqueued." />
            )}
          </section>

          <section>
            <h2 className="group-label">Worker Pools</h2>
            {pools.data && pools.data.length > 0 ? (
              <div className="panel">
                {pools.data.slice(0, 5).map((p) => {
                  const stale = now - p.heartbeat_at > STALE_AFTER_SECONDS
                  return (
                    <Link key={p.worker_pool_id} to="/processes" className="row-link !py-3">
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-sm font-medium">
                          {p.host}
                          <span className="ml-2 font-mono text-xs font-normal text-gray-500 dark:text-neutral-400">
                            pid {p.pid}
                          </span>
                        </p>
                        <p className="mt-0.5 text-xs text-gray-500 dark:text-neutral-400">
                          {plural(p.concurrency, 'worker')} · {plural(p.job_names?.length ?? 0, 'job type')}
                        </p>
                      </div>
                      <Pill tone={stale ? 'warning' : 'success'} dot>
                        {timeAgo(p.heartbeat_at)}
                      </Pill>
                    </Link>
                  )
                })}
              </div>
            ) : (
              <EmptyState
                icon={HardDrives}
                title="No Worker Pools Online"
                text="Jobs stay queued until a worker pool for this namespace starts."
              />
            )}
          </section>
        </div>
      </div>
    </div>
  )
}
