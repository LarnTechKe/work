import { useEffect, useId, useState } from 'react'
import { CaretDown } from '@phosphor-icons/react'
import { useJobNames } from '../../hooks/useApi'
import { plural } from '../../lib/format'

const OTHER = '__other__'

/**
 * Chooses the job to run from the ones live workers handle. Typing a name by
 * hand is still possible, but it is a deliberate step: a mistyped name creates
 * a job nothing will ever pick up.
 */
export default function JobPicker({
  value,
  onChange,
  label = 'Job',
}: {
  value: string
  /** `unknown` is true when the name was typed rather than picked. */
  onChange: (name: string, unknown: boolean) => void
  label?: string
}) {
  const id = useId()
  const { data, isLoading } = useJobNames()
  const jobs = data?.jobs || []
  const known = jobs.some((j) => j.name === value)
  const [typing, setTyping] = useState(false)

  // A value that is not on the list (editing an old schedule) is a typed one.
  useEffect(() => {
    if (data && value && !known) setTyping(true)
  }, [data, value, known])

  const noWorkers = !!data && jobs.length === 0
  const manual = typing || noWorkers

  return (
    <div>
      <label className="field-label" htmlFor={id}>{label}</label>
      {!noWorkers && (
        <div className="relative">
          <select
            id={id}
            required={!manual}
            value={manual ? OTHER : value}
            disabled={isLoading}
            onChange={(e) => {
              if (e.target.value === OTHER) {
                setTyping(true)
                onChange('', true)
              } else {
                setTyping(false)
                onChange(e.target.value, false)
              }
            }}
            className="input appearance-none pr-10"
          >
            <option value="" disabled>
              {isLoading ? 'Loading jobs…' : 'Choose a job'}
            </option>
            {jobs.map((j) => (
              <option key={j.name} value={j.name}>
                {j.name}
              </option>
            ))}
            <option value={OTHER}>Another job name…</option>
          </select>
          <CaretDown
            className="pointer-events-none absolute right-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400"
            aria-hidden="true"
          />
        </div>
      )}

      {manual && (
        <input
          type="text"
          required
          autoFocus={typing}
          aria-label="Job name"
          value={value}
          onChange={(e) => onChange(e.target.value, true)}
          className={`input font-mono ${noWorkers ? '' : 'mt-2'}`}
          placeholder="service:job_name"
        />
      )}

      {noWorkers ? (
        <p className="field-hint text-amber-700 dark:text-amber-400">
          No worker is running in this namespace, so there are no jobs to choose from. A job you add now waits until a
          worker that handles it starts.
        </p>
      ) : manual ? (
        <p className="field-hint text-amber-700 dark:text-amber-400">
          No running worker handles this name. It must match the worker's job name exactly, or the job never runs.
        </p>
      ) : (
        data && <p className="field-hint">{plural(jobs.length, 'job')} handled by the workers running in this namespace.</p>
      )}
    </div>
  )
}
