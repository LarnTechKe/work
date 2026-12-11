import { useState } from 'react'
import { ArrowsClockwise } from '@phosphor-icons/react'
import { useRetryJobs, useDeleteRetryJob } from '../hooks/useApi'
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
import type { RetryJob } from '../api/types'

export default function RetryJobs() {
  const [page, setPage] = useState(1)
  const { data, isLoading, error, refetch } = useRetryJobs(page)
  const deleteJob = useDeleteRetryJob()
  const toast = useToast()
  const [confirm, setConfirm] = useState<{ retryAt: number; jobId: string } | null>(null)
  const [selected, setSelected] = useState<RetryJob | null>(null)

  const jobs = data?.jobs || []
  const count = data?.count || 0

  function handleDelete() {
    if (confirm) {
      deleteJob.mutate(
        { retryAt: confirm.retryAt, jobId: confirm.jobId },
        { onSuccess: () => toast.success('Job removed from the retry queue'), onError: toast.error },
      )
    }
    setConfirm(null)
  }

  return (
    <div className="page-wide">
      <PageHeader
        title="Retrying"
        description={data ? `${plural(count, 'job')} failed and will run again.` : 'Jobs that failed and will run again.'}
      />

      {isLoading ? (
        <ListSkeleton />
      ) : error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : (
        <DataTable<RetryJob>
          rowKey={(j) => `${j.id}-${j.retry_at}`}
          columns={[
            { header: 'Job', accessor: (j) => <JobCell name={j.name} id={j.id} /> },
            { header: 'Fails', accessor: (j) => <Pill tone="warning">{j.fails || 0}</Pill> },
            { header: 'Error', accessor: (j) => <ErrorCell err={j.err} /> },
            { header: 'Next Try', accessor: (j) => <Muted title={formatTime(j.retry_at)}>{timeAgo(j.retry_at)}</Muted> },
            {
              header: '',
              align: 'right',
              accessor: (j) => (
                <Button
                  variant="danger-ghost"
                  size="xs"
                  onClick={(e) => {
                    e.stopPropagation()
                    setConfirm({ retryAt: j.retry_at, jobId: j.id })
                  }}
                >
                  Delete
                </Button>
              ),
            },
          ]}
          data={jobs}
          onRowClick={setSelected}
          empty={{ icon: ArrowsClockwise, title: 'Nothing Is Retrying', text: 'A job that fails shows up here until its next attempt.' }}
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
                setConfirm({ retryAt: selected.retry_at, jobId: selected.id })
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
        title="Delete This Job?"
        message="It leaves the retry queue and will not run again."
        confirmLabel="Delete job"
        onConfirm={handleDelete}
        onCancel={() => setConfirm(null)}
      />
    </div>
  )
}
