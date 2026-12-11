import { useState, type FormEvent } from 'react'
import { ClockCounterClockwise, MagnifyingGlass } from '@phosphor-icons/react'
import { useHistoryJobs, useHistoryJobByID } from '../hooks/useApi'
import { formatTime, plural, timeAgo } from '../lib/format'
import DataTable, { ErrorCell, JobCell, Muted } from './common/DataTable'
import Pagination from './common/Pagination'
import JobDetailModal, { statusTones } from './common/JobDetailModal'
import PageHeader from './ui/PageHeader'
import Pill from './ui/Pill'
import Button from './ui/Button'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import type { HistoryJob } from '../api/types'

export default function JobHistory() {
  const [page, setPage] = useState(1)
  const [idTerm, setIdTerm] = useState('')
  const [activeId, setActiveId] = useState('')
  const [selected, setSelected] = useState<HistoryJob | null>(null)

  const list = useHistoryJobs(page)
  const byId = useHistoryJobByID(activeId || null)

  function handleSearch(e: FormEvent) {
    e.preventDefault()
    setActiveId(idTerm.trim())
    setPage(1)
  }

  function handleClear() {
    setIdTerm('')
    setActiveId('')
    setPage(1)
  }

  const searching = !!activeId
  const jobs = searching ? (byId.data ? [byId.data] : []) : list.data?.jobs || []
  const count = list.data?.count || 0
  const loading = searching ? byId.isLoading : list.isLoading
  // A job ID that is not in history is an empty result, not a failure to load.
  const error = searching ? null : list.error

  return (
    <div className="page-wide">
      <PageHeader
        title="History"
        description={
          list.data
            ? `${plural(count, 'finished job')} from the last 15 days.`
            : 'Finished jobs from the last 15 days.'
        }
      />

      <form onSubmit={handleSearch} className="mb-4 flex flex-wrap items-center gap-2" role="search">
        <div className="relative min-w-0 flex-1 basis-64">
          <MagnifyingGlass
            className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400"
            aria-hidden="true"
          />
          <input
            type="search"
            value={idTerm}
            onChange={(e) => setIdTerm(e.target.value)}
            placeholder="Find a job by its ID"
            aria-label="Job ID"
            className="input pl-10 font-mono placeholder:font-sans"
          />
        </div>
        <Button type="submit" disabled={!idTerm.trim()} className="!h-11">
          Search
        </Button>
        {searching && (
          <Button variant="ghost" onClick={handleClear} className="!h-11">
            Clear
          </Button>
        )}
      </form>

      {loading ? (
        <ListSkeleton />
      ) : error ? (
        <ErrorState error={error} onRetry={() => list.refetch()} />
      ) : (
        <DataTable<HistoryJob>
          rowKey={(j) => `${j.id}-${j.completed_at}`}
          columns={[
            { header: 'Job', accessor: (j) => <JobCell name={j.name} id={j.id} /> },
            {
              header: 'Result',
              accessor: (j) => (
                <Pill tone={statusTones[j.status] || 'error'} dot>
                  {j.status}
                </Pill>
              ),
            },
            { header: 'Error', accessor: (j) => <ErrorCell err={j.err} /> },
            {
              header: 'Finished',
              align: 'right',
              accessor: (j) => <Muted title={formatTime(j.completed_at)}>{timeAgo(j.completed_at)}</Muted>,
            },
          ]}
          data={jobs}
          onRowClick={setSelected}
          empty={
            searching
              ? {
                  icon: MagnifyingGlass,
                  title: 'No job with that ID',
                  text: 'Check the ID is complete. History only keeps jobs for 15 days.',
                }
              : {
                  icon: ClockCounterClockwise,
                  title: 'No history yet',
                  text: 'Jobs appear here once a worker has finished them.',
                }
          }
        />
      )}

      {!searching && <Pagination page={page} totalItems={count} onPageChange={setPage} />}

      <JobDetailModal open={!!selected} job={selected} onClose={() => setSelected(null)} />
    </div>
  )
}
