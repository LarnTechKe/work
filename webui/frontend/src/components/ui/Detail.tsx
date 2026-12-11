import type { ReactNode } from 'react'

/** Label and value pairs, one per line, for the detail of a single record. */
export function Facts({ items }: { items: { label: string; value: ReactNode }[] }) {
  return (
    <dl className="panel">
      {items.map((item) => (
        <div key={item.label} className="row !items-start !py-3">
          <dt className="w-32 shrink-0 text-sm text-gray-500 dark:text-neutral-400">{item.label}</dt>
          <dd className="min-w-0 flex-1 break-words text-sm font-medium">{item.value}</dd>
        </div>
      ))}
    </dl>
  )
}

export function Section({ label, children }: { label: string; children: ReactNode }) {
  return (
    <section>
      <h3 className="group-label">{label}</h3>
      {children}
    </section>
  )
}

export function CodeBlock({ children, tone = 'neutral' }: { children: string; tone?: 'neutral' | 'error' }) {
  return (
    <pre
      className={`code overflow-x-auto whitespace-pre-wrap break-words rounded-xl border p-4 ${
        tone === 'error'
          ? 'border-red-500/20 bg-red-500/5 text-red-700 dark:text-red-400'
          : 'border-gray-200 bg-gray-50 text-kPrimary dark:border-neutral-800 dark:bg-neutral-950 dark:text-neutral-200'
      }`}
    >
      {children}
    </pre>
  )
}

/** A short identifier shown in monospace. */
export function Mono({ children }: { children: ReactNode }) {
  return <span className="break-all font-mono text-xs text-gray-500 dark:text-neutral-400">{children}</span>
}
