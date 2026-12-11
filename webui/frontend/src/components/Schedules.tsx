import { useCallback, useState, type FormEvent } from 'react'
import { CalendarDots, PencilSimple, Play, Plus, Trash } from '@phosphor-icons/react'
import {
  usePeriodicSchedules,
  useAddPeriodicSchedule,
  useDeletePeriodicSchedule,
  useTogglePeriodicSchedule,
  useRunPeriodicSchedule,
  useJobNames,
} from '../hooks/useApi'
import { describe, toSpec, defaultFrequency } from '../lib/cron'
import { buildArgs, payloadText } from '../lib/payload'
import { formatTime, plural, prettyJSON, timeAgo } from '../lib/format'
import DataTable, { Muted } from './common/DataTable'
import ConfirmDialog from './common/ConfirmDialog'
import JobPicker from './forms/JobPicker'
import PayloadField from './forms/PayloadField'
import FrequencyField from './forms/FrequencyField'
import PageHeader from './ui/PageHeader'
import Pill from './ui/Pill'
import Button from './ui/Button'
import Banner from './ui/Banner'
import { Drawer, Modal } from './ui/Overlay'
import { CodeBlock, Facts, Section } from './ui/Detail'
import { ErrorState } from './ui/EmptyState'
import { ListSkeleton } from './ui/Skeleton'
import { useToast } from './ui/Toast'
import type { PeriodicSchedule, ScheduleRun, ScheduleRunStatus } from '../api/types'

interface FormState {
  /** The schedule being edited, or null for a new one. */
  editing: PeriodicSchedule | null
  name: string
  job_name: string
  unknownJob: boolean
  spec: string
  payload: string
}

const newForm = (): FormState => ({
  editing: null,
  name: '',
  job_name: '',
  unknownJob: false,
  spec: toSpec(defaultFrequency),
  payload: '',
})

const runLabel: Record<ScheduleRunStatus, string> = {
  success: 'Ran',
  retry: 'Failed, retrying',
  dead: 'Failed',
  missed: 'Did not run',
  pending: 'Running now',
}

const runDot: Record<ScheduleRunStatus, string> = {
  success: 'bg-emerald-500',
  retry: 'bg-amber-500',
  dead: 'bg-red-500',
  missed: 'bg-white ring-2 ring-inset ring-red-500 dark:bg-neutral-900',
  pending: 'bg-gray-300 dark:bg-neutral-600',
}

function problems(runs: ScheduleRun[]) {
  return {
    missed: runs.filter((r) => r.status === 'missed').length,
    failed: runs.filter((r) => r.status === 'dead').length,
  }
}

/** One mark per recent tick, oldest on the left. */
function RunStrip({ schedule }: { schedule: PeriodicSchedule }) {
  if (!schedule.enabled) return <Muted>Paused</Muted>
  const runs = schedule.recent || []
  if (runs.length === 0) return <Muted>No runs yet</Muted>
  const { missed, failed } = problems(runs)
  const summary =
    missed + failed === 0
      ? `Last ${plural(runs.length, 'run')} on time`
      : [missed && `${missed} missed`, failed && `${failed} failed`].filter(Boolean).join(', ')
  return (
    <div>
      <ul className="flex items-center gap-[3px]" aria-label={`Last ${plural(runs.length, 'run')}: ${summary}`}>
        {runs.map((r) => (
          <li
            key={r.at}
            title={`${formatTime(r.at)}: ${runLabel[r.status]}`}
            className={`h-3.5 w-1.5 rounded-sm ${runDot[r.status]}`}
          />
        ))}
      </ul>
      <p
        className={`mt-1 whitespace-nowrap text-2xs ${
          missed + failed > 0 ? 'font-medium text-red-600 dark:text-red-400' : 'text-gray-400 dark:text-neutral-500'
        }`}
      >
        {summary}
      </p>
    </div>
  )
}

function StatusPill({ schedule }: { schedule: PeriodicSchedule }) {
  if (schedule.spec_error) return <Pill tone="error" dot>Invalid cron</Pill>
  if (!schedule.enabled) return <Pill tone="neutral" dot>Paused</Pill>
  if (!schedule.handled) return <Pill tone="warning" dot>No worker</Pill>
  return <Pill tone="success" dot>Enabled</Pill>
}

export default function Schedules() {
  const { data, isLoading, error, refetch } = usePeriodicSchedules()
  const jobNames = useJobNames()
  const saveSchedule = useAddPeriodicSchedule()
  const deleteSchedule = useDeletePeriodicSchedule()
  const toggleSchedule = useTogglePeriodicSchedule()
  const runSchedule = useRunPeriodicSchedule()
  const toast = useToast()

  const [form, setForm] = useState<FormState | null>(null)
  const [specValid, setSpecValid] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null)
  const [selectedName, setSelectedName] = useState<string | null>(null)

  const schedules = data || []
  const zone = jobNames.data?.timezone || 'UTC'
  const enabled = schedules.filter((s) => s.enabled).length
  const selected = schedules.find((s) => s.name === selectedName) || null
  const onValidity = useCallback((valid: boolean) => setSpecValid(valid), [])

  /** Whether workers in this namespace read the payload from a body. */
  function wrappedFor(jobName: string) {
    const job = jobNames.data?.jobs.find((j) => j.name === jobName)
    return job ? job.body_wrapped : !!jobNames.data?.body_wrapped
  }

  function openNew() {
    setFormError(null)
    setForm(newForm())
  }

  function openEdit(s: PeriodicSchedule) {
    setFormError(null)
    setSelectedName(null)
    setForm({
      editing: s,
      name: s.name,
      job_name: s.job_name,
      unknownJob: !s.handled,
      spec: s.spec,
      payload: payloadText(s.args),
    })
  }

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (!form) return
    setFormError(null)

    const name = form.name.trim()
    if (!form.editing && schedules.some((s) => s.name.toLowerCase() === name.toLowerCase())) {
      setFormError(`There is already a schedule named "${name}". Edit that one, or choose another name.`)
      return
    }
    const built = buildArgs(form.payload, wrappedFor(form.job_name), form.editing?.args)
    if (!built.ok) {
      setFormError(built.error)
      return
    }

    const editing = form.editing
    saveSchedule.mutate(
      {
        name,
        job_name: form.job_name.trim(),
        spec: form.spec.trim(),
        args: built.args,
        enabled: editing ? editing.enabled : true,
        allow_unknown: form.unknownJob,
      },
      {
        onSuccess: () => {
          toast.success(editing ? `Schedule "${name}" updated` : `Schedule "${name}" created`)
          setForm(null)
        },
        onError: (err) => setFormError(err instanceof Error ? err.message : 'The schedule could not be saved.'),
      },
    )
  }

  function toggle(s: PeriodicSchedule) {
    toggleSchedule.mutate(
      { name: s.name, enabled: !s.enabled },
      { onSuccess: () => toast.success(`Schedule "${s.name}" ${s.enabled ? 'paused' : 'enabled'}`), onError: toast.error },
    )
  }

  function runNow(s: PeriodicSchedule) {
    runSchedule.mutate(s.name, {
      onSuccess: () => toast.success(`${s.job_name} enqueued to run now`),
      onError: toast.error,
    })
  }

  return (
    <div className="page-wide">
      <PageHeader
        title="Schedules"
        description={
          data
            ? `${plural(schedules.length, 'recurring job')}, ${enabled} enabled.`
            : 'Jobs that are enqueued on a repeating schedule.'
        }
        actions={
          <Button icon={Plus} onClick={openNew}>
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
                  <p className="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium">
                    {s.name}
                    {(s.spec_error || !s.enabled || !s.handled) && <StatusPill schedule={s} />}
                  </p>
                  <p className="mt-0.5 whitespace-nowrap font-mono text-2xs text-gray-400 dark:text-neutral-500">{s.job_name}</p>
                </div>
              ),
            },
            {
              header: 'Runs',
              accessor: (s) => (
                <div>
                  <p className="whitespace-nowrap">{describe(s.spec, zone) || 'Custom schedule'}</p>
                  <p className="mt-0.5 font-mono text-2xs text-gray-400 dark:text-neutral-500">{s.spec}</p>
                </div>
              ),
            },
            {
              header: 'Next run',
              accessor: (s) =>
                s.next_runs?.length ? (
                  <div>
                    <p className="whitespace-nowrap font-medium">{timeAgo(s.next_runs[0])}</p>
                    <p className="mt-0.5 whitespace-nowrap text-2xs text-gray-400 dark:text-neutral-500">{formatTime(s.next_runs[0])}</p>
                  </div>
                ) : (
                  <Muted>-</Muted>
                ),
            },
            { header: 'Recent runs', accessor: (s) => <RunStrip schedule={s} /> },
            {
              header: '',
              align: 'right',
              accessor: (s) => (
                <div className="flex justify-end gap-1" onClick={(e) => e.stopPropagation()}>
                  <Button variant="ghost" size="xs" icon={Play} onClick={() => runNow(s)} disabled={runSchedule.isPending}>
                    Run now
                  </Button>
                  <Button variant="ghost" size="xs" onClick={() => toggle(s)}>
                    {s.enabled ? 'Pause' : 'Enable'}
                  </Button>
                  <Button
                    variant="ghost"
                    size="xs"
                    icon={PencilSimple}
                    iconOnly
                    label={`Edit ${s.name}`}
                    title="Edit"
                    onClick={() => openEdit(s)}
                  />
                  <Button
                    variant="danger-ghost"
                    size="xs"
                    icon={Trash}
                    iconOnly
                    label={`Delete ${s.name}`}
                    title="Delete"
                    onClick={() => setConfirmDelete(s.name)}
                  />
                </div>
              ),
            },
          ]}
          data={schedules}
          onRowClick={(s) => setSelectedName(s.name)}
          empty={{
            icon: CalendarDots,
            title: 'No schedules yet',
            text: 'Create one to run a job on a repeating schedule, without redeploying a worker.',
          }}
        />
      )}

      <Modal
        open={!!form}
        title={form?.editing ? 'Edit schedule' : 'New schedule'}
        description={
          form?.editing
            ? 'Changes apply from the next run. Runs already waiting are replaced.'
            : 'Runs a job again and again, starting with the next time shown below.'
        }
        onClose={() => setForm(null)}
        footer={
          <>
            <Button variant="outline" onClick={() => setForm(null)}>
              Cancel
            </Button>
            <Button type="submit" form="schedule-form" loading={saveSchedule.isPending} disabled={!specValid}>
              {form?.editing ? 'Save changes' : 'Create schedule'}
            </Button>
          </>
        }
      >
        {form && (
          <form id="schedule-form" onSubmit={handleSubmit} className="space-y-5">
            <div>
              <label className="field-label" htmlFor="schedule-name">Name</label>
              <input
                id="schedule-name"
                type="text"
                required
                autoFocus={!form.editing}
                disabled={!!form.editing}
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                className="input disabled:opacity-60"
                placeholder="Hourly outbox drain"
              />
              {form.editing && <p className="field-hint">A schedule's name cannot change. Create a new one to rename it.</p>}
            </div>

            <JobPicker
              value={form.job_name}
              onChange={(job_name, unknownJob) => setForm({ ...form, job_name, unknownJob })}
              label="Job to run"
            />

            <FrequencyField
              key={form.editing?.name || 'new'}
              spec={form.spec}
              onChange={(spec) => setForm((f) => (f ? { ...f, spec } : f))}
              onValidity={onValidity}
            />

            <PayloadField
              value={form.payload}
              onChange={(payload) => setForm({ ...form, payload })}
              wrapped={wrappedFor(form.job_name)}
            />

            {formError && <Banner tone="error" title="Could not save the schedule">{formError}</Banner>}
          </form>
        )}
      </Modal>

      <Drawer
        open={!!selected}
        eyebrow="Schedule"
        title={selected?.name || ''}
        onClose={() => setSelectedName(null)}
        footer={
          selected && (
            <>
              <Button icon={Play} onClick={() => runNow(selected)} loading={runSchedule.isPending}>
                Run now
              </Button>
              <Button variant="outline" icon={PencilSimple} onClick={() => openEdit(selected)}>
                Edit
              </Button>
              <Button variant="outline" onClick={() => toggle(selected)}>
                {selected.enabled ? 'Pause' : 'Enable'}
              </Button>
              <Button
                variant="danger-ghost"
                onClick={() => {
                  setConfirmDelete(selected.name)
                  setSelectedName(null)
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
            {selected.spec_error && (
              <Banner tone="error" title="This schedule cannot run">{selected.spec_error}. Edit it to fix the expression.</Banner>
            )}
            {!selected.spec_error && selected.enabled && !selected.handled && (
              <Banner tone="warning" title="No worker handles this job">
                No running worker in this namespace handles <span className="font-mono">{selected.job_name}</span>, so its
                runs wait until one starts. Check the job name, or that the worker is running.
              </Banner>
            )}
            <Facts
              items={[
                { label: 'Job', value: <span className="font-mono text-xs">{selected.job_name}</span> },
                { label: 'Runs', value: describe(selected.spec, zone) || 'Custom schedule' },
                { label: 'Cron', value: <Pill mono>{selected.spec}</Pill> },
                { label: 'Status', value: <StatusPill schedule={selected} /> },
                {
                  label: 'Next run',
                  value: selected.next_runs?.length ? `${formatTime(selected.next_runs[0])} (${timeAgo(selected.next_runs[0])})` : '-',
                },
                { label: 'Created', value: formatTime(selected.created_at) },
                { label: 'Last changed', value: formatTime(selected.updated_at) },
              ]}
            />
            <Section label="Recent runs">
              {!selected.enabled ? (
                <p className="px-1 text-sm text-gray-500 dark:text-neutral-400">Paused. Nothing runs until it is enabled.</p>
              ) : selected.recent?.length ? (
                <ul className="divide-y divide-gray-100 rounded-lg border border-gray-100 dark:divide-neutral-800 dark:border-neutral-800">
                  {[...selected.recent].reverse().map((r) => (
                    <li key={r.at} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
                      <span className="text-gray-600 dark:text-neutral-300">{formatTime(r.at)}</span>
                      <span className="flex items-center gap-2">
                        <span className={`h-2 w-2 rounded-full ${runDot[r.status]}`} aria-hidden="true" />
                        <span className={r.status === 'missed' || r.status === 'dead' ? 'font-medium text-red-600 dark:text-red-400' : ''}>
                          {runLabel[r.status]}
                        </span>
                      </span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="px-1 text-sm text-gray-500 dark:text-neutral-400">
                  No run has been due since this schedule was last changed.
                </p>
              )}
            </Section>
            <Section label="Payload">
              {selected.args && Object.keys(selected.args).length > 0 ? (
                <CodeBlock>{prettyJSON(selected.args)}</CodeBlock>
              ) : (
                <p className="px-1 text-sm text-gray-500 dark:text-neutral-400">None. The job runs without a payload.</p>
              )}
            </Section>
          </>
        )}
      </Drawer>

      <ConfirmDialog
        open={!!confirmDelete}
        title="Delete this schedule?"
        message={`"${confirmDelete}" stops running, including the runs already waiting. Runs in progress finish.`}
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
