import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { CaretDown, PaperPlaneTilt } from '@phosphor-icons/react'
import { useEnqueueJob } from '../hooks/useApi'
import { useWorkspace } from '../context/WorkspaceContext'
import PageHeader from './ui/PageHeader'
import Button from './ui/Button'
import Chip from './ui/Chip'
import Toggle from './ui/Toggle'
import Banner from './ui/Banner'

type Strategy = 'exponential' | 'linear' | 'fixed'

const delayPresets = [
  { label: 'Now', val: '' },
  { label: '30s', val: '30' },
  { label: '1m', val: '60' },
  { label: '5m', val: '300' },
  { label: '1h', val: '3600' },
  { label: '24h', val: '86400' },
]

export default function EnqueueJob() {
  const enqueue = useEnqueueJob()
  const { context, workspace } = useWorkspace()
  const namespace = context?.namespace || workspace?.namespace || ''

  const [form, setForm] = useState({
    job_name: '',
    args: '',
    delay: '',
    enableRetry: false,
    max_retries: '3',
    strategy: 'exponential' as Strategy,
    base_delay: '60',
  })
  const [result, setResult] = useState<{ id: string; name: string; delayed: boolean } | null>(null)
  const [error, setError] = useState<string | null>(null)

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setResult(null)
    setError(null)

    let args: Record<string, unknown> = {}
    if (form.args.trim()) {
      try {
        args = JSON.parse(form.args)
      } catch {
        setError('The arguments are not valid JSON. Check for a missing quote or comma.')
        return
      }
    }

    const delay = form.delay ? parseInt(form.delay, 10) : 0
    const retry = form.enableRetry
      ? {
          max_retries: parseInt(form.max_retries, 10) || 3,
          strategy: form.strategy,
          base_delay: parseInt(form.base_delay, 10) || 60,
        }
      : undefined

    enqueue.mutate(
      { job_name: form.job_name, args, delay, retry },
      {
        onSuccess: (job) => {
          setResult({ id: job.id, name: form.job_name, delayed: delay > 0 })
          setForm({ ...form, job_name: '', args: '', delay: '' })
        },
        onError: (err) => setError(err instanceof Error ? err.message : 'The job could not be enqueued.'),
      },
    )
  }

  const baseDelay = form.base_delay || '60'
  const strategyHint: Record<Strategy, string> = {
    exponential: 'The wait grows with every attempt. Right for most jobs.',
    linear: `The wait grows by ${baseDelay}s with every attempt.`,
    fixed: `Every attempt waits ${baseDelay}s.`,
  }

  return (
    <div className="page">
      <PageHeader
        title="Enqueue a Job"
        description={
          namespace ? (
            <>
              Adds one job to <span className="font-semibold text-kPrimary dark:text-white">{namespace}</span>.
            </>
          ) : (
            'Adds one job to the selected namespace.'
          )
        }
      />

      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="panel space-y-5 p-5 sm:p-6">
          <div>
            <label className="field-label" htmlFor="job-name">Job name</label>
            <input
              id="job-name"
              type="text"
              required
              value={form.job_name}
              onChange={(e) => setForm({ ...form, job_name: e.target.value })}
              className="input"
              placeholder="send_email"
            />
            <p className="field-hint">Must match a job a worker pool in this namespace handles.</p>
          </div>

          <div>
            <label className="field-label" htmlFor="job-args">Arguments</label>
            <textarea
              id="job-args"
              value={form.args}
              onChange={(e) => setForm({ ...form, args: e.target.value })}
              className="input font-mono"
              rows={5}
              placeholder={'{\n  "to": "user@example.com",\n  "subject": "Hello"\n}'}
            />
            <p className="field-hint">Optional. A JSON object.</p>
          </div>

          <div>
            <label className="field-label" htmlFor="job-delay">Delay in seconds</label>
            <input
              id="job-delay"
              type="number"
              min="0"
              value={form.delay}
              onChange={(e) => setForm({ ...form, delay: e.target.value })}
              className="input sm:max-w-[200px]"
              placeholder="0"
            />
            <div className="mt-2 flex flex-wrap gap-1.5">
              {delayPresets.map((preset) => (
                <Chip
                  key={preset.label}
                  active={(form.delay || '') === preset.val}
                  onClick={() => setForm({ ...form, delay: preset.val })}
                >
                  {preset.label}
                </Chip>
              ))}
            </div>
          </div>
        </div>

        <div className="panel p-5 sm:p-6">
          <Toggle
            checked={form.enableRetry}
            onChange={(enableRetry) => setForm({ ...form, enableRetry })}
            label="Custom retry policy"
            hint="Off uses the policy the worker registered for this job."
          />

          {form.enableRetry && (
            <div className="mt-5 space-y-3 border-t border-gray-100 pt-5 dark:border-neutral-800">
              <div className="grid gap-4 sm:grid-cols-3">
                <div>
                  <label className="field-label" htmlFor="retry-max">Max retries</label>
                  <input
                    id="retry-max"
                    type="number"
                    min="1"
                    value={form.max_retries}
                    onChange={(e) => setForm({ ...form, max_retries: e.target.value })}
                    className="input"
                  />
                </div>
                <div>
                  <label className="field-label" htmlFor="retry-strategy">Backoff</label>
                  <div className="relative">
                    <select
                      id="retry-strategy"
                      value={form.strategy}
                      onChange={(e) => setForm({ ...form, strategy: e.target.value as Strategy })}
                      className="input appearance-none pr-10"
                    >
                      <option value="exponential">Exponential</option>
                      <option value="linear">Linear</option>
                      <option value="fixed">Fixed</option>
                    </select>
                    <CaretDown
                      className="pointer-events-none absolute right-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400"
                      aria-hidden="true"
                    />
                  </div>
                </div>
                <div>
                  <label className="field-label" htmlFor="retry-base">Base delay in seconds</label>
                  <input
                    id="retry-base"
                    type="number"
                    min="1"
                    value={form.base_delay}
                    onChange={(e) => setForm({ ...form, base_delay: e.target.value })}
                    className="input"
                  />
                </div>
              </div>
              <p className="field-hint !mt-0">{strategyHint[form.strategy]}</p>
            </div>
          )}
        </div>

        {error && <Banner tone="error" title="Could Not Enqueue the Job">{error}</Banner>}
        {result && (
          <Banner tone="success" title="Job Enqueued">
            <span className="font-medium text-kPrimary dark:text-white">{result.name}</span> was added with ID{' '}
            <span className="font-mono">{result.id}</span>. See it under{' '}
            <Link to={result.delayed ? '/scheduled' : '/queues'} className="font-medium text-kPrimary underline dark:text-white">
              {result.delayed ? 'Scheduled' : 'Queues'}
            </Link>
            .
          </Banner>
        )}

        <Button type="submit" icon={PaperPlaneTilt} loading={enqueue.isPending}>
          Enqueue job
        </Button>
      </form>
    </div>
  )
}
