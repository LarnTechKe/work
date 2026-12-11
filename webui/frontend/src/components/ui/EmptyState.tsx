import type { ReactNode } from 'react'
import { WarningCircle, type Icon } from '@phosphor-icons/react'
import Button from './Button'

/**
 * Icon circle, one title, one line, one action. `bare` drops the panel border
 * for use inside an existing panel.
 */
export default function EmptyState({
  icon: IconComponent,
  title,
  text,
  bare,
  children,
}: {
  icon: Icon
  title: string
  text?: string
  bare?: boolean
  children?: ReactNode
}) {
  return (
    <div className={`${bare ? '' : 'panel'} px-6 py-10 text-center`}>
      <div className="mx-auto mb-4 flex h-14 w-14 items-center justify-center rounded-full bg-gray-100 dark:bg-neutral-800">
        <IconComponent className="h-6 w-6 text-gray-400 dark:text-neutral-500" aria-hidden="true" />
      </div>
      <p className="text-base font-semibold text-kPrimary dark:text-white">{title}</p>
      {text && <p className="mx-auto mt-1 max-w-sm text-sm text-gray-500 dark:text-neutral-400">{text}</p>}
      {children && <div className="mt-5 flex justify-center gap-2">{children}</div>}
    </div>
  )
}

export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const message = error instanceof Error ? error.message : 'Something went wrong.'
  return (
    <EmptyState icon={WarningCircle} title="Could Not Load This" text={message}>
      {onRetry && (
        <Button variant="outline" onClick={onRetry}>
          Try again
        </Button>
      )}
    </EmptyState>
  )
}
