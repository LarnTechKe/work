import { useState } from 'react'
import { ArrowCounterClockwise, CheckCircle, Trash } from '@phosphor-icons/react'
import {
  useDeadJobs,
  useDeleteDeadJob,
  useRetryDeadJob,
  useDeleteAllDeadJobs,
  useRetryAllDeadJobs,
} from '../hooks/useApi'
import { formatTime, plural, timeAgo } from '../lib/format'
import DataTable, { ErrorCell, JobCell, Muted } from './common/DataTable'
import Pagination from './common/Pagination'
import ConfirmDialog from './common/ConfirmDialog'
import JobDetailModal from './common/JobDetailModal'
import PageHeader from './ui/PageHeader'
import Pill from './ui/Pill'
import Button from './ui/Button'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import { useToast } from './ui/Toast'
import type { DeadJob } from '../api/types'

type ConfirmAction =
  | { type: 'delete'; diedAt: number; jobId: string }
  | { type: 'retry'; diedAt: number; jobId: string }
  | { type: 'deleteAll' }
  | { type: 'retryAll' }

export default function DeadJobs() {
  const [page, setPage] = useState(1)
  const { data, isLoading, error, refetch } = useDeadJobs(page)
  const deleteJob = useDeleteDeadJob()
  const retryJob = useRetryDeadJob()
  const deleteAll = useDeleteAllDeadJobs()
  const retryAll = useRetryAllDeadJobs()
  const toast = useToast()
  const [confirm, setConfirm] = useState<ConfirmAction | null>(null)
  const [selected, setSelected] = useState<DeadJob | null>(null)

  const jobs = data?.jobs || []
  const count = data?.count || 0

  const dialogs: Record<ConfirmAction['type'], { title: string; message: string; label: string; variant: 'danger' | 'primary' }> = {
    delete: { title: 'Delete this job?', message: 'It is removed for good and cannot be retried later.', label: 'Delete job', variant: 'danger' },
    retry: { title: 'Retry this job?', message: 'It goes back on its queue and runs as soon as a worker is free.', label: 'Retry job', variant: 'primary' },
    deleteAll: {
      title: `Delete all ${count.toLocaleString()} dead jobs?`,
      message: 'Every dead job in this namespace is removed for good. This cannot be undone.',
      label: 'Delete all',
      variant: 'danger',
    },
    retryAll: {
      title: `Retry all ${count.toLocaleString()} dead jobs?`,
      message: 'Every dead job in this namespace goes back on its queue.',
      label: 'Retry all',
      variant: 'primary',
    },
  }
  const dialog = confirm ? dialogs[confirm.type] : null

  function handleConfirm() {
    if (!confirm) return
    const done = (message: string) => ({ onSuccess: () => toast.success(message), onError: toast.error })
    switch (confirm.type) {
      case 'delete':
        deleteJob.mutate({ diedAt: confirm.diedAt, jobId: confirm.jobId }, done('Dead job deleted'))
        break
      case 'retry':
        retryJob.mutate({ diedAt: confirm.diedAt, jobId: confirm.jobId }, done('Job sent back to its queue'))
        break
      case 'deleteAll':
        deleteAll.mutate(undefined, done('All dead jobs deleted'))
        break
      case 'retryAll':
        retryAll.mutate(undefined, done('All dead jobs sent back to their queues'))
        break
    }
    setConfirm(null)
  }

  return (
    <div className="page-wide">
      <PageHeader
        title="Dead"
        description={data ? `${plural(count, 'job')} ran out of retries.` : 'Jobs that ran out of retries.'}
        actions={
          count > 0 && (
            <>
              <Button variant="outline" icon={ArrowCounterClockwise} onClick={() => setConfirm({ type: 'retryAll' })}>
                Retry all
              </Button>
              <Button variant="danger-ghost" icon={Trash} onClick={() => setConfirm({ type: 'deleteAll' })}>
                Delete all
              </Button>
            </>
          )
        }
      />

      {isLoading ? (
        <ListSkeleton />
      ) : error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : (
        <DataTable<DeadJob>
          rowKey={(j) => `${j.id}-${j.died_at}`}
          columns={[
            { header: 'Job', accessor: (j) => <JobCell name={j.name} id={j.id} /> },
            { header: 'Fails', accessor: (j) => <Pill tone="error">{j.fails || 0}</Pill> },
            { header: 'Error', accessor: (j) => <ErrorCell err={j.err} /> },
            { header: 'Died', accessor: (j) => <Muted title={formatTime(j.died_at)}>{timeAgo(j.died_at)}</Muted> },
            {
              header: '',
              align: 'right',
              accessor: (j) => (
                <div className="flex justify-end gap-1" onClick={(e) => e.stopPropagation()}>
                  <Button variant="ghost" size="xs" onClick={() => setConfirm({ type: 'retry', diedAt: j.died_at, jobId: j.id })}>
                    Retry
                  </Button>
                  <Button variant="danger-ghost" size="xs" onClick={() => setConfirm({ type: 'delete', diedAt: j.died_at, jobId: j.id })}>
                    Delete
                  </Button>
                </div>
              ),
            },
          ]}
          data={jobs}
          onRowClick={setSelected}
          empty={{ icon: CheckCircle, title: 'No dead jobs', text: 'A job lands here when it has failed more times than it is allowed to retry.' }}
        />
      )}

      <Pagination page={page} totalItems={count} onPageChange={setPage} />

      <JobDetailModal
        open={!!selected}
        job={selected}
        onClose={() => setSelected(null)}
        actions={
          selected && (
            <>
              <Button
                onClick={() => {
                  setConfirm({ type: 'retry', diedAt: selected.died_at, jobId: selected.id })
                  setSelected(null)
                }}
              >
                Retry job
              </Button>
              <Button
                variant="danger-ghost"
                onClick={() => {
                  setConfirm({ type: 'delete', diedAt: selected.died_at, jobId: selected.id })
                  setSelected(null)
                }}
              >
                Delete job
              </Button>
            </>
          )
        }
      />

      <ConfirmDialog
        open={!!confirm}
        title={dialog?.title || ''}
        message={dialog?.message || ''}
        confirmLabel={dialog?.label}
        variant={dialog?.variant}
        onConfirm={handleConfirm}
        onCancel={() => setConfirm(null)}
      />
    </div>
  )
}
