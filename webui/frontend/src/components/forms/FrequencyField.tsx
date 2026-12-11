import { useEffect, useState } from 'react'
import { CaretDown } from '@phosphor-icons/react'
import { useCronPreview } from '../../hooks/useApi'
import { describe, fromSpec, parseTime, timeValue, toSpec, weekdays, type Frequency } from '../../lib/cron'
import { formatTime, timeAgo } from '../../lib/format'

const kinds: { value: Frequency['kind']; label: string }[] = [
  { value: 'minutes', label: 'Every few minutes' },
  { value: 'hourly', label: 'Every hour' },
  { value: 'daily', label: 'Every day' },
  { value: 'weekly', label: 'Every week' },
  { value: 'custom', label: 'Custom cron expression' },
]

const minuteSteps = [1, 2, 5, 10, 15, 20, 30]

function useDebounced<T>(value: T, ms: number): T {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), ms)
    return () => clearTimeout(timer)
  }, [value, ms])
  return debounced
}

function Select({
  label,
  value,
  onChange,
  children,
}: {
  label: string
  value: string | number
  onChange: (value: string) => void
  children: React.ReactNode
}) {
  return (
    <div className="relative">
      <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} className="input appearance-none pr-10">
        {children}
      </select>
      <CaretDown className="pointer-events-none absolute right-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" aria-hidden="true" />
    </div>
  )
}

/**
 * Sets how often a schedule runs. Plain choices cover the usual cases and
 * write the cron expression; the next runs are shown so the result can be
 * checked before saving.
 */
export default function FrequencyField({
  spec,
  onChange,
  onValidity,
}: {
  spec: string
  onChange: (spec: string) => void
  onValidity?: (valid: boolean) => void
}) {
  const [frequency, setFrequency] = useState<Frequency>(() => fromSpec(spec))
  const debounced = useDebounced(spec, 300)
  const preview = useCronPreview(debounced)
  const zone = preview.data?.timezone || 'UTC'
  const settled = debounced === spec && !preview.isFetching
  const invalid = settled && spec.trim() !== '' && preview.isError

  useEffect(() => {
    onValidity?.(settled && preview.isSuccess)
  }, [settled, preview.isSuccess, onValidity])

  function update(next: Frequency) {
    setFrequency(next)
    onChange(toSpec(next))
  }

  function changeKind(kind: Frequency['kind']) {
    if (kind === frequency.kind) return
    const time = 'hour' in frequency ? { hour: frequency.hour, minute: frequency.minute } : { hour: 0, minute: 0 }
    if (kind === 'minutes') update({ kind, every: 5 })
    else if (kind === 'hourly') update({ kind, minute: 0 })
    else if (kind === 'daily') update({ kind, ...time })
    else if (kind === 'weekly') update({ kind, day: 1, ...time })
    else update({ kind: 'custom', spec })
  }

  return (
    <div>
      <span className="field-label">Runs</span>
      <div className="grid gap-2 sm:grid-cols-2">
        <Select label="How often" value={frequency.kind} onChange={(v) => changeKind(v as Frequency['kind'])}>
          {kinds.map((k) => (
            <option key={k.value} value={k.value}>{k.label}</option>
          ))}
        </Select>

        {frequency.kind === 'minutes' && (
          <Select label="Interval" value={frequency.every} onChange={(v) => update({ kind: 'minutes', every: +v })}>
            {[...new Set([...minuteSteps, frequency.every])].sort((a, b) => a - b).map((n) => (
              <option key={n} value={n}>{n === 1 ? 'Every minute' : `Every ${n} minutes`}</option>
            ))}
          </Select>
        )}

        {frequency.kind === 'hourly' && (
          <Select label="Minute of the hour" value={frequency.minute} onChange={(v) => update({ kind: 'hourly', minute: +v })}>
            {[...new Set([0, 5, 10, 15, 20, 30, 45, frequency.minute])].sort((a, b) => a - b).map((m) => (
              <option key={m} value={m}>{m === 0 ? 'On the hour' : `At ${m} minutes past`}</option>
            ))}
          </Select>
        )}

        {frequency.kind === 'daily' && (
          <input
            type="time"
            aria-label={`Time of day, ${zone}`}
            required
            value={timeValue(frequency.hour, frequency.minute)}
            onChange={(e) => update({ kind: 'daily', ...parseTime(e.target.value) })}
            className="input"
          />
        )}

        {frequency.kind === 'weekly' && (
          <div className="grid grid-cols-2 gap-2">
            <Select label="Day of the week" value={frequency.day} onChange={(v) => update({ ...frequency, day: +v })}>
              {weekdays.map((d, i) => (
                <option key={d} value={i}>{d}</option>
              ))}
            </Select>
            <input
              type="time"
              aria-label={`Time of day, ${zone}`}
              required
              value={timeValue(frequency.hour, frequency.minute)}
              onChange={(e) => update({ ...frequency, ...parseTime(e.target.value) })}
              className="input"
            />
          </div>
        )}

        {frequency.kind === 'custom' && (
          <input
            type="text"
            aria-label="Cron expression"
            required
            value={spec}
            onChange={(e) => {
              setFrequency({ kind: 'custom', spec: e.target.value })
              onChange(e.target.value)
            }}
            className="input font-mono"
            placeholder="0 2 * * 1-5"
            spellCheck={false}
          />
        )}
      </div>

      {(frequency.kind === 'daily' || frequency.kind === 'weekly') && (
        <p className="field-hint">The time is in {zone}, the zone the workers schedule in.</p>
      )}
      {frequency.kind === 'custom' && (
        <p className="field-hint">Minute, hour, day of month, month, day of week. Times are in {zone}.</p>
      )}

      <div
        className={`mt-3 rounded-lg border px-3.5 py-3 text-sm ${
          invalid
            ? 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300'
            : 'border-gray-100 bg-gray-50 dark:border-neutral-800 dark:bg-neutral-900'
        }`}
        aria-live="polite"
      >
        {invalid ? (
          <p>{preview.error instanceof Error ? preview.error.message : 'That is not a valid cron expression.'}</p>
        ) : preview.data && debounced === spec ? (
          <>
            <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="font-medium">{describe(spec, zone) || 'Custom schedule'}</span>
              <span className="rounded bg-white px-1.5 py-0.5 font-mono text-xs text-gray-600 ring-1 ring-gray-200 dark:bg-neutral-800 dark:text-neutral-300 dark:ring-neutral-700">
                {spec.trim()}
              </span>
            </p>
            <p className="mt-1.5 text-xs text-gray-500 dark:text-neutral-400">
              Next: {preview.data.next_runs.slice(0, 3).map((t, i) => (
                <span key={t}>
                  {i > 0 && ', '}
                  {i === 0 ? `${formatTime(t)} (${timeAgo(t)})` : formatTime(t)}
                </span>
              ))}{' '}
              your time.
            </p>
          </>
        ) : (
          <p className="text-gray-500 dark:text-neutral-400">{spec.trim() ? 'Checking…' : 'Enter a cron expression to see when it runs.'}</p>
        )}
      </div>
    </div>
  )
}
