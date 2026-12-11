import type { ReactNode } from 'react'
import { CheckCircle, Info, Warning, XCircle } from '@phosphor-icons/react'

const tones = {
  info: { tile: 'bg-sky-500/10 text-sky-600 dark:text-sky-400', icon: Info },
  success: { tile: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400', icon: CheckCircle },
  warning: { tile: 'bg-amber-500/10 text-amber-600 dark:text-amber-400', icon: Warning },
  error: { tile: 'bg-red-500/10 text-red-600 dark:text-red-400', icon: XCircle },
}

/** Callout with an icon tile. */
export default function Banner({
  tone = 'info',
  title,
  children,
}: {
  tone?: keyof typeof tones
  title?: string
  children?: ReactNode
}) {
  const t = tones[tone]
  return (
    <div
      role={tone === 'error' || tone === 'warning' ? 'alert' : 'status'}
      className="flex items-start gap-3 rounded-2xl border border-gray-200 bg-white py-3.5 pl-4 pr-4 dark:border-neutral-800 dark:bg-neutral-900"
    >
      <div className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl ${t.tile}`}>
        <t.icon className="h-[18px] w-[18px]" aria-hidden="true" />
      </div>
      <div className="min-w-0 flex-1 pt-0.5">
        {title && <p className="text-sm font-semibold text-kPrimary dark:text-white">{title}</p>}
        {children && (
          <div className={`text-[13px] leading-relaxed text-gray-500 dark:text-neutral-400 ${title ? 'mt-0.5' : ''}`}>
            {children}
          </div>
        )}
      </div>
    </div>
  )
}
