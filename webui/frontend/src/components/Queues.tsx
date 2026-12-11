import { Tray } from '@phosphor-icons/react'
import { useQueues } from '../hooks/useApi'
import { formatDuration, plural } from '../lib/format'
import DataTable from './common/DataTable'
import PageHeader from './ui/PageHeader'
import Pill, { type Tone } from './ui/Pill'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import type { Queue } from '../api/types'

// How long the oldest job has waited: fine under 10s, slow under a minute, backed up beyond.
function latencyTone(seconds: number): Tone {
  if (seconds < 10) return 'success'
  if (seconds < 60) return 'warning'
  return 'error'
}

export default function Queues() {
  const { data, isLoading, error, refetch } = useQueues()
  const queues = data ?? []
  const jobs = queues.reduce((sum, q) => sum + q.count, 0)

  return (
    <div className="page-wide">
      <PageHeader
        title="Queues"
        description={
          data
            ? `${plural(jobs, 'job')} waiting across ${plural(queues.length, 'queue')}.`
            : 'Jobs waiting for a worker, by job name.'
        }
      />

      {isLoading ? (
        <ListSkeleton />
      ) : error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : (
        <DataTable<Queue>
          rowKey={(q) => q.job_name}
          columns={[
            { header: 'Job Name', accessor: (q) => <span className="font-medium">{q.job_name}</span> },
            {
              header: 'Oldest Waiting',
              accessor: (q) =>
                q.latency > 0 ? (
                  <Pill tone={latencyTone(q.latency)} dot>
                    {formatDuration(q.latency)}
                  </Pill>
                ) : (
                  <span className="text-gray-300 dark:text-neutral-600">-</span>
                ),
            },
            {
              header: 'Queued',
              align: 'right',
              accessor: (q) => <span className="font-semibold">{q.count.toLocaleString()}</span>,
            },
          ]}
          data={queues}
          empty={{ icon: Tray, title: 'No queues yet', text: 'A queue appears here once a job is enqueued.' }}
        />
      )}
    </div>
  )
}
