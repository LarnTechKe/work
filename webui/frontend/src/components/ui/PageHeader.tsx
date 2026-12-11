import type { ReactNode } from 'react'

/** One title per screen, with a line saying what the screen holds right now. */
export default function PageHeader({
  title,
  description,
  actions,
}: {
  title: string
  description?: ReactNode
  actions?: ReactNode
}) {
  return (
    <div className="mb-5 flex flex-wrap items-start justify-between gap-x-4 gap-y-3 md:mb-6">
      <div className="min-w-0">
        <h1 className="text-xl md:text-2xl">{title}</h1>
        {description && <p className="mt-1 text-sm text-gray-500 dark:text-neutral-400">{description}</p>}
      </div>
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
    </div>
  )
}
