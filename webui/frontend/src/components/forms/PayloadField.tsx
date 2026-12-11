import { useId, useState } from 'react'
import { Plus } from '@phosphor-icons/react'

/**
 * The job's payload. Most scheduled jobs need none, so the editor stays out of
 * the way until asked for.
 */
export default function PayloadField({
  value,
  onChange,
  wrapped,
}: {
  value: string
  onChange: (value: string) => void
  /** Workers read the payload from a "body" argument; it is wrapped on save. */
  wrapped: boolean
}) {
  const id = useId()
  const [open, setOpen] = useState(value.trim() !== '')
  const shown = open || value.trim() !== ''

  if (!shown) {
    return (
      <div>
        <span className="field-label">Payload</span>
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed border-gray-200 px-3.5 py-3 dark:border-neutral-700">
          <p className="text-sm text-gray-500 dark:text-neutral-400">None. The job runs without a payload.</p>
          <button
            type="button"
            onClick={() => setOpen(true)}
            className="inline-flex items-center gap-1 text-sm font-medium text-accent-dark hover:underline dark:text-accent-light"
          >
            <Plus className="h-3.5 w-3.5" aria-hidden="true" />
            Add a payload
          </button>
        </div>
      </div>
    )
  }

  return (
    <div>
      <div className="flex items-baseline justify-between">
        <label className="field-label" htmlFor={id}>Payload</label>
        <button
          type="button"
          onClick={() => {
            onChange('')
            setOpen(false)
          }}
          className="text-xs font-medium text-gray-500 hover:text-ink hover:underline dark:text-neutral-400 dark:hover:text-white"
        >
          Remove
        </button>
      </div>
      <textarea
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="input font-mono"
        rows={4}
        spellCheck={false}
        placeholder={'{\n  "days": 30\n}'}
      />
      <p className="field-hint">
        {wrapped
          ? 'JSON. Workers here read it as the job body, so it is wrapped for you. Type only the payload.'
          : 'A JSON object passed to the job as its arguments.'}
      </p>
    </div>
  )
}
