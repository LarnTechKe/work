import type { ReactNode } from 'react'
import Pill, { type Tone } from '../ui/Pill'
import { Drawer } from '../ui/Overlay'
import { CodeBlock, Facts, Mono, Section } from '../ui/Detail'
import { formatTime, prettyJSON, timeAgo } from '../../lib/format'

interface JobData {
  name?: string
  id?: string
  t?: number
  args?: Record<string, unknown> | null
  fails?: number
  err?: string
  failed_at?: number
  retry_at?: number
  run_at?: number
  died_at?: number
  completed_at?: number
  status?: string
  unique?: boolean
  unique_key?: string
  max_retries?: number | null
  backoff_base?: number | null
  backoff_type?: number | null
}

interface Props {
  open: boolean
  job: JobData | null
  onClose: () => void
  actions?: ReactNode
}

const backoffLabels: Record<number, string> = { 0: 'Exponential', 1: 'Linear', 2: 'Fixed' }

export const statusTones: Record<string, Tone> = { success: 'success', retry: 'warning', dead: 'error' }

function When({ epoch }: { epoch?: number }) {
  if (!epoch) return <>-</>
  return (
    <>
      {formatTime(epoch)} <span className="font-normal text-gray-500 dark:text-neutral-400">({timeAgo(epoch)})</span>
    </>
  )
}

export default function JobDetailModal({ open, job, onClose, actions }: Props) {
  if (!job) return null

  const facts: { label: string; value: ReactNode }[] = [
    { label: 'Job ID', value: <Mono>{job.id || '-'}</Mono> },
    { label: 'Enqueued', value: <When epoch={job.t} /> },
  ]
  if (job.status) {
    facts.push({
      label: 'Status',
      value: (
        <Pill tone={statusTones[job.status] || 'error'} dot>
          {job.status}
        </Pill>
      ),
    })
  }
  if (job.completed_at) facts.push({ label: 'Completed', value: <When epoch={job.completed_at} /> })
  if (job.run_at) facts.push({ label: 'Scheduled for', value: <When epoch={job.run_at} /> })
  if (job.retry_at) facts.push({ label: 'Retry at', value: <When epoch={job.retry_at} /> })
  if (job.died_at) facts.push({ label: 'Died', value: <When epoch={job.died_at} /> })
  if (job.failed_at) facts.push({ label: 'Last failed', value: <When epoch={job.failed_at} /> })
  if (job.fails) facts.push({ label: 'Failures', value: <span className="text-red-600 dark:text-red-400">{job.fails}</span> })
  if (job.unique) facts.push({ label: 'Unique', value: 'Yes' })
  if (job.unique_key) facts.push({ label: 'Unique key', value: <Mono>{job.unique_key}</Mono> })
  if (job.max_retries != null) facts.push({ label: 'Max retries', value: String(job.max_retries) })
  if (job.backoff_type != null) facts.push({ label: 'Backoff', value: backoffLabels[job.backoff_type] || 'Unknown' })
  if (job.backoff_base != null) facts.push({ label: 'Backoff base', value: `${job.backoff_base}s` })

  const hasArgs = job.args && Object.keys(job.args).length > 0

  return (
    <Drawer open={open} eyebrow="Job" title={job.name || 'Unknown Job'} onClose={onClose} footer={actions}>
      <Facts items={facts} />
      {job.err && (
        <Section label="Error">
          <CodeBlock tone="error">{job.err}</CodeBlock>
        </Section>
      )}
      <Section label="Arguments">
        {hasArgs ? (
          <CodeBlock>{prettyJSON(job.args)}</CodeBlock>
        ) : (
          <p className="px-1 text-sm text-gray-500 dark:text-neutral-400">This job has no arguments.</p>
        )}
      </Section>
    </Drawer>
  )
}
