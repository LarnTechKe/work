import { useState } from 'react'
import { Cpu, HardDrives } from '@phosphor-icons/react'
import { useWorkerPools, useBusyWorkers } from '../hooks/useApi'
import { formatTime, plural, prettyJSON, timeAgo } from '../lib/format'
import DataTable, { Muted } from './common/DataTable'
import PageHeader from './ui/PageHeader'
import Pill from './ui/Pill'
import Tabs from './ui/Tabs'
import { Drawer } from './ui/Overlay'
import { CodeBlock, Facts, Mono, Section } from './ui/Detail'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import type { WorkerPoolHeartbeat, WorkerObservation } from '../api/types'

type Tab = 'pools' | 'busy'

function JobTypes({ names }: { names?: string[] }) {
  if (!names?.length) return <span className="text-gray-300 dark:text-neutral-600">-</span>
  return (
    <div className="flex flex-wrap gap-1">
      {names.map((name) => (
        <Pill key={name}>{name}</Pill>
      ))}
    </div>
  )
}

export default function Processes() {
  const pools = useWorkerPools()
  const busy = useBusyWorkers()
  const [tab, setTab] = useState<Tab>('pools')
  const [selectedPool, setSelectedPool] = useState<WorkerPoolHeartbeat | null>(null)
  const [selectedWorker, setSelectedWorker] = useState<WorkerObservation | null>(null)

  const poolCount = pools.data?.length ?? 0
  const busyCount = busy.data?.length ?? 0
  const active = tab === 'pools' ? pools : busy

  return (
    <div className="page-wide">
      <PageHeader
        title="Workers"
        description={`${plural(poolCount, 'pool')} online, ${plural(busyCount, 'worker')} running a job right now.`}
      />

      <div className="mb-4">
        <Tabs<Tab>
          value={tab}
          onChange={setTab}
          items={[
            { label: 'Pools', value: 'pools', count: poolCount },
            { label: 'Busy Workers', value: 'busy', count: busyCount },
          ]}
        />
      </div>

      {active.isLoading ? (
        <ListSkeleton />
      ) : active.error ? (
        <ErrorState error={active.error} onRetry={() => active.refetch()} />
      ) : tab === 'pools' ? (
        <DataTable<WorkerPoolHeartbeat>
          rowKey={(p) => p.worker_pool_id}
          columns={[
            {
              header: 'Host',
              accessor: (p) => (
                <div>
                  <p className="font-medium">{p.host}</p>
                  <p className="mt-0.5 font-mono text-2xs text-gray-400 dark:text-neutral-500">pid {p.pid}</p>
                </div>
              ),
            },
            { header: 'Workers', accessor: (p) => <span className="font-semibold">{p.concurrency}</span> },
            { header: 'Job Types', accessor: (p) => <JobTypes names={p.job_names} /> },
            {
              header: 'Heartbeat',
              align: 'right',
              accessor: (p) => <Muted title={formatTime(p.heartbeat_at)}>{timeAgo(p.heartbeat_at)}</Muted>,
            },
          ]}
          data={pools.data ?? []}
          onRowClick={setSelectedPool}
          empty={{
            icon: HardDrives,
            title: 'No Worker Pools Online',
            text: 'Jobs stay queued until a worker pool for this namespace starts.',
          }}
        />
      ) : (
        <DataTable<WorkerObservation>
          rowKey={(w) => w.worker_id}
          columns={[
            {
              header: 'Job',
              accessor: (w) => (
                <div>
                  <p className="font-medium">{w.job_name || '-'}</p>
                  <p className="mt-0.5 font-mono text-2xs text-gray-400 dark:text-neutral-500">{w.job_id || '-'}</p>
                </div>
              ),
            },
            { header: 'Worker', accessor: (w) => <Mono>{w.worker_id}</Mono> },
            {
              header: 'Checkin',
              accessor: (w) =>
                w.checkin ? (
                  <span className="text-xs" title={formatTime(w.checkin_at)}>
                    {w.checkin}
                  </span>
                ) : (
                  <span className="text-gray-300 dark:text-neutral-600">-</span>
                ),
            },
            {
              header: 'Started',
              align: 'right',
              accessor: (w) => <Muted title={formatTime(w.started_at)}>{timeAgo(w.started_at)}</Muted>,
            },
          ]}
          data={busy.data ?? []}
          onRowClick={setSelectedWorker}
          empty={{ icon: Cpu, title: 'No Workers Are Busy', text: 'Every worker is idle and waiting for a job.' }}
        />
      )}

      <Drawer
        open={!!selectedPool}
        eyebrow="Worker pool"
        title={selectedPool ? `${selectedPool.host} · pid ${selectedPool.pid}` : ''}
        onClose={() => setSelectedPool(null)}
      >
        {selectedPool && (
          <>
            <Facts
              items={[
                { label: 'Pool ID', value: <Mono>{selectedPool.worker_pool_id}</Mono> },
                { label: 'Host', value: selectedPool.host },
                { label: 'PID', value: selectedPool.pid },
                { label: 'Concurrency', value: selectedPool.concurrency },
                { label: 'Started', value: formatTime(selectedPool.started_at) },
                { label: 'Last heartbeat', value: `${formatTime(selectedPool.heartbeat_at)} (${timeAgo(selectedPool.heartbeat_at)})` },
              ]}
            />
            <Section label="Job Types">
              <JobTypes names={selectedPool.job_names} />
            </Section>
            <Section label={`Worker IDs (${selectedPool.worker_ids?.length ?? 0})`}>
              <CodeBlock>{(selectedPool.worker_ids ?? []).join('\n') || 'None'}</CodeBlock>
            </Section>
          </>
        )}
      </Drawer>

      <Drawer
        open={!!selectedWorker}
        eyebrow="Busy worker"
        title={selectedWorker?.job_name || 'Worker'}
        onClose={() => setSelectedWorker(null)}
      >
        {selectedWorker && (
          <>
            <Facts
              items={[
                { label: 'Worker ID', value: <Mono>{selectedWorker.worker_id}</Mono> },
                { label: 'Job', value: selectedWorker.job_name || '-' },
                { label: 'Job ID', value: <Mono>{selectedWorker.job_id || '-'}</Mono> },
                { label: 'Started', value: `${formatTime(selectedWorker.started_at)} (${timeAgo(selectedWorker.started_at)})` },
                { label: 'Checkin', value: selectedWorker.checkin || '-' },
                { label: 'Checkin at', value: formatTime(selectedWorker.checkin_at) },
              ]}
            />
            {selectedWorker.args_json && (
              <Section label="Arguments">
                <CodeBlock>{prettyJSON(selectedWorker.args_json)}</CodeBlock>
              </Section>
            )}
          </>
        )}
      </Drawer>
    </div>
  )
}
