import { useState } from 'react'
import { Timer } from '@phosphor-icons/react'
import { useScheduledJobs, useDeleteScheduledJob } from '../hooks/useApi'
import { formatTime, plural, timeAgo } from '../lib/format'
import DataTable, { JobCell } from './common/DataTable'
import Pagination from './common/Pagination'
import ConfirmDialog from './common/ConfirmDialog'
import JobDetailModal from './common/JobDetailModal'
import PageHeader from './ui/PageHeader'
import Button from './ui/Button'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import { useToast } from './ui/Toast'
import type { ScheduledJob } from '../api/types'

export default function ScheduledJobs() {
  const [page, setPage] = useState(1)
  const { data, isLoading, error, refetch } = useScheduledJobs(page)
  const deleteJob = useDeleteScheduledJob()
  const toast = useToast()
  const [confirm, setConfirm] = useState<{ runAt: number; jobId: string } | null>(null)
  const [selected, setSelected] = useState<ScheduledJob | null>(null)

  const jobs = data?.jobs || []
  const count = data?.count || 0

  function handleDelete() {
    if (confirm) {
      deleteJob.mutate(
        { runAt: confirm.runAt, jobId: confirm.jobId },
        { onSuccess: () => toast.success('Scheduled job deleted'), onError: toast.error },
      )
    }
    setConfirm(null)
  }

  return (
    <div className="page-wide">
      <PageHeader
        title="Scheduled"
        description={data ? `${plural(count, 'job')} waiting for a set time.` : 'Jobs waiting for a set time.'}
      />

      {isLoading ? (
        <ListSkeleton />
      ) : error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : (
        <DataTable<ScheduledJob>
          rowKey={(j) => `${j.id}-${j.run_at}`}
          columns={[
            { header: 'Job', accessor: (j) => <JobCell name={j.name} id={j.id} /> },
            {
              header: 'Runs',
              accessor: (j) => (
                <div>
                  <p className="whitespace-nowrap font-medium">
                    {timeAgo(j.run_at)}
                    {j.run_at < Date.now() / 1000 - 60 && (
                      <span
                        className="ml-2 rounded bg-amber-500/10 px-1.5 py-0.5 text-2xs font-medium text-amber-700 dark:text-amber-400"
                        title="Its time has passed and no worker has picked it up. Check that a running worker handles this job name."
                      >
                        Overdue
                      </span>
                    )}
                  </p>
                  <p className="mt-0.5 whitespace-nowrap text-2xs text-gray-400 dark:text-neutral-500">{formatTime(j.run_at)}</p>
                </div>
              ),
            },
            {
              header: 'Arguments',
              accessor: (j) =>
                j.args && Object.keys(j.args).length > 0 ? (
                  <span className="block max-w-[260px] truncate font-mono text-xs text-gray-500 dark:text-neutral-400">
                    {JSON.stringify(j.args)}
                  </span>
                ) : (
                  <span className="text-gray-300 dark:text-neutral-600">-</span>
                ),
            },
            {
              header: '',
              align: 'right',
              accessor: (j) => (
                <Button
                  variant="danger-ghost"
                  size="xs"
                  onClick={(e) => {
                    e.stopPropagation()
                    setConfirm({ runAt: j.run_at, jobId: j.id })
                  }}
                >
                  Delete
                </Button>
              ),
            },
          ]}
          data={jobs}
          onRowClick={setSelected}
          empty={{ icon: Timer, title: 'Nothing is scheduled', text: 'Jobs enqueued with a delay wait here until their time comes.' }}
        />
      )}

      <Pagination page={page} totalItems={count} onPageChange={setPage} />

      <JobDetailModal
        open={!!selected}
        job={selected}
        onClose={() => setSelected(null)}
        actions={
          selected && (
            <Button
              variant="danger"
              onClick={() => {
                setConfirm({ runAt: selected.run_at, jobId: selected.id })
                setSelected(null)
              }}
            >
              Delete job
            </Button>
          )
        }
      />

      <ConfirmDialog
        open={!!confirm}
        title="Delete this job?"
        message="It will not run at its scheduled time."
        confirmLabel="Delete job"
        onConfirm={handleDelete}
        onCancel={() => setConfirm(null)}
      />
    </div>
  )
}
