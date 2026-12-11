import { useState, type FormEvent } from 'react'
import { CalendarDots, Plus } from '@phosphor-icons/react'
import {
  usePeriodicSchedules,
  useAddPeriodicSchedule,
  useDeletePeriodicSchedule,
  useTogglePeriodicSchedule,
} from '../hooks/useApi'
import { formatTime, plural, prettyJSON } from '../lib/format'
import DataTable, { Muted } from './common/DataTable'
import ConfirmDialog from './common/ConfirmDialog'
import PageHeader from './ui/PageHeader'
import Pill from './ui/Pill'
import Button from './ui/Button'
import Chip from './ui/Chip'
import Banner from './ui/Banner'
import { Drawer, Modal } from './ui/Overlay'
import { CodeBlock, Facts, Section } from './ui/Detail'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import { useToast } from './ui/Toast'
import type { PeriodicSchedule } from '../api/types'

const presets = [
  { label: 'Every minute', spec: '* * * * *' },
  { label: 'Every 5 minutes', spec: '*/5 * * * *' },
  { label: 'Hourly', spec: '0 * * * *' },
  { label: 'Daily at midnight', spec: '0 0 * * *' },
  { label: 'Daily at 2 AM', spec: '0 2 * * *' },
  { label: 'Mondays', spec: '0 0 * * 1' },
]

const emptyForm = { name: '', job_name: '', spec: '', args: '' }

function StatusPill({ enabled }: { enabled: boolean }) {
  return (
    <Pill tone={enabled ? 'success' : 'neutral'} dot>
      {enabled ? 'Enabled' : 'Paused'}
    </Pill>
  )
}

export default function Schedules() {
  const { data, isLoading, error, refetch } = usePeriodicSchedules()
  const addSchedule = useAddPeriodicSchedule()
  const deleteSchedule = useDeletePeriodicSchedule()
  const toggleSchedule = useTogglePeriodicSchedule()
  const toast = useToast()

  const [showForm, setShowForm] = useState(false)
  const [form, setForm] = useState(emptyForm)
  const [formError, setFormError] = useState<string | null>(null)
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null)
  const [selected, setSelected] = useState<PeriodicSchedule | null>(null)

  const schedules = data || []
  const enabled = schedules.filter((s) => s.enabled).length

  function closeForm() {
    setShowForm(false)
    setFormError(null)
  }

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setFormError(null)
    let args: Record<string, unknown> | undefined
    if (form.args.trim()) {
      try {
        args = JSON.parse(form.args)
      } catch {
        setFormError('The arguments are not valid JSON. Check for a missing quote or comma.')
        return
      }
    }
    addSchedule.mutate(
      { name: form.name, job_name: form.job_name, spec: form.spec, args, enabled: true },
      {
        onSuccess: () => {
          toast.success(`Schedule "${form.name}" created`)
          setForm(emptyForm)
          closeForm()
        },
        onError: (err) => setFormError(err instanceof Error ? err.message : 'The schedule could not be created.'),
      },
    )
  }

  function toggle(s: PeriodicSchedule) {
    toggleSchedule.mutate(
      { name: s.name, enabled: !s.enabled },
      { onSuccess: () => toast.success(`Schedule "${s.name}" ${s.enabled ? 'paused' : 'enabled'}`), onError: toast.error },
    )
  }

  return (
    <div className="page-wide">
      <PageHeader
        title="Schedules"
        description={
          data
            ? `${plural(schedules.length, 'recurring job')}, ${enabled} enabled.`
            : 'Jobs that are enqueued on a cron schedule.'
        }
        actions={
          <Button icon={Plus} onClick={() => setShowForm(true)}>
            New schedule
          </Button>
        }
      />

      {isLoading ? (
        <ListSkeleton />
      ) : error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : (
        <DataTable<PeriodicSchedule>
          rowKey={(s) => s.name}
          columns={[
            {
              header: 'Name',
              accessor: (s) => (
                <div>
                  <p className="font-medium">{s.name}</p>
                  <p className="mt-0.5 text-2xs text-gray-400 dark:text-neutral-500">{s.job_name}</p>
                </div>
              ),
            },
            { header: 'Cron', accessor: (s) => <Pill mono>{s.spec}</Pill> },
            { header: 'Status', accessor: (s) => <StatusPill enabled={s.enabled} /> },
            { header: 'Created', accessor: (s) => <Muted>{formatTime(s.created_at)}</Muted> },
            {
              header: '',
              align: 'right',
              accessor: (s) => (
                <div className="flex justify-end gap-1" onClick={(e) => e.stopPropagation()}>
                  <Button variant="ghost" size="xs" onClick={() => toggle(s)}>
                    {s.enabled ? 'Pause' : 'Enable'}
                  </Button>
                  <Button variant="danger-ghost" size="xs" onClick={() => setConfirmDelete(s.name)}>
                    Delete
                  </Button>
                </div>
              ),
            },
          ]}
          data={schedules}
          onRowClick={setSelected}
          empty={{
            icon: CalendarDots,
            title: 'No schedules yet',
            text: 'Create one to enqueue a job on a cron schedule, without redeploying a worker.',
          }}
        />
      )}

      <Modal
        open={showForm}
        title="New schedule"
        description="Enqueues a job every time the cron expression matches."
        onClose={closeForm}
        footer={
          <>
            <Button variant="outline" onClick={closeForm}>
              Cancel
            </Button>
            <Button type="submit" form="schedule-form" loading={addSchedule.isPending}>
              Create schedule
            </Button>
          </>
        }
      >
        <form id="schedule-form" onSubmit={handleSubmit} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label className="field-label" htmlFor="schedule-name">Schedule name</label>
              <input
                id="schedule-name"
                type="text"
                required
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                className="input"
                placeholder="daily-cleanup"
              />
            </div>
            <div>
              <label className="field-label" htmlFor="schedule-job">Job name</label>
              <input
                id="schedule-job"
                type="text"
                required
                value={form.job_name}
                onChange={(e) => setForm({ ...form, job_name: e.target.value })}
                className="input"
                placeholder="cleanup_old_records"
              />
            </div>
          </div>

          <div>
            <label className="field-label" htmlFor="schedule-spec">Cron expression</label>
            <input
              id="schedule-spec"
              type="text"
              required
              value={form.spec}
              onChange={(e) => setForm({ ...form, spec: e.target.value })}
              className="input font-mono"
              placeholder="0 2 * * *"
            />
            <div className="mt-2 flex flex-wrap gap-1.5">
              {presets.map((p) => (
                <Chip key={p.spec} active={form.spec === p.spec} onClick={() => setForm({ ...form, spec: p.spec })}>
                  {p.label}
                </Chip>
              ))}
            </div>
          </div>

          <div>
            <label className="field-label" htmlFor="schedule-args">Arguments</label>
            <textarea
              id="schedule-args"
              value={form.args}
              onChange={(e) => setForm({ ...form, args: e.target.value })}
              className="input font-mono"
              rows={3}
              placeholder='{"days": 30, "batch_size": 100}'
            />
            <p className="field-hint">Optional. A JSON object passed to the job each time it runs.</p>
          </div>

          {formError && <Banner tone="error" title="Could not create the schedule">{formError}</Banner>}
        </form>
      </Modal>

      <Drawer
        open={!!selected}
        eyebrow="Schedule"
        title={selected?.name || ''}
        onClose={() => setSelected(null)}
        footer={
          selected && (
            <>
              <Button
                variant={selected.enabled ? 'outline' : 'primary'}
                onClick={() => {
                  toggle(selected)
                  setSelected(null)
                }}
              >
                {selected.enabled ? 'Pause schedule' : 'Enable schedule'}
              </Button>
              <Button
                variant="danger-ghost"
                onClick={() => {
                  setConfirmDelete(selected.name)
                  setSelected(null)
                }}
              >
                Delete
              </Button>
            </>
          )
        }
      >
        {selected && (
          <>
            <Facts
              items={[
                { label: 'Job', value: selected.job_name },
                { label: 'Cron', value: <Pill mono>{selected.spec}</Pill> },
                { label: 'Status', value: <StatusPill enabled={selected.enabled} /> },
                { label: 'Created', value: formatTime(selected.created_at) },
                { label: 'Updated', value: formatTime(selected.updated_at) },
              ]}
            />
            <Section label="Arguments">
              {selected.args && Object.keys(selected.args).length > 0 ? (
                <CodeBlock>{prettyJSON(selected.args)}</CodeBlock>
              ) : (
                <p className="px-1 text-sm text-gray-500 dark:text-neutral-400">This schedule passes no arguments.</p>
              )}
            </Section>
          </>
        )}
      </Drawer>

      <ConfirmDialog
        open={!!confirmDelete}
        title="Delete this schedule?"
        message={`"${confirmDelete}" stops enqueueing its job. Jobs it already enqueued still run.`}
        confirmLabel="Delete schedule"
        onConfirm={() => {
          if (confirmDelete) {
            deleteSchedule.mutate(confirmDelete, {
              onSuccess: () => toast.success('Schedule deleted'),
              onError: toast.error,
            })
          }
          setConfirmDelete(null)
        }}
        onCancel={() => setConfirmDelete(null)}
      />
    </div>
  )
}
