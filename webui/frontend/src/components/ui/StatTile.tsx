import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import type { Icon } from '@phosphor-icons/react'
import IconTile from './IconTile'
import type { Tone } from './Pill'

/** One number with its label. A link when it leads to the list behind the number. */
export default function StatTile({
  label,
  value,
  detail,
  icon,
  tone = 'neutral',
  to,
}: {
  label: string
  value: ReactNode
  detail?: ReactNode
  icon?: Icon
  tone?: Tone
  to?: string
}) {
  const body = (
    <>
      <div className="flex items-center justify-between gap-2">
        <p className="truncate text-sm text-gray-500 dark:text-neutral-400">{label}</p>
        {icon && <IconTile icon={icon} tone={tone} size="sm" />}
      </div>
      <p className="mt-2 text-2xl font-bold leading-tight tracking-tight">{value}</p>
      {detail && <p className="mt-1 truncate text-xs text-gray-500 dark:text-neutral-400">{detail}</p>}
    </>
  )
  const base = 'block rounded-xl border border-gray-200 bg-white p-4 dark:border-neutral-800 dark:bg-neutral-900'

  if (to) {
    return (
      <Link to={to} className={`${base} transition-colors hover:bg-gray-50 dark:hover:bg-neutral-800/60`}>
        {body}
      </Link>
    )
  }
  return <div className={base}>{body}</div>
}
