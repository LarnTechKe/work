import { useEffect, useRef, type ReactNode } from 'react'
import { X } from '@phosphor-icons/react'

/** Closes on Escape, moves focus into the panel, and gives it back on close. */
function useDialog(open: boolean, onClose: () => void) {
  const panel = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const previous = document.activeElement as HTMLElement | null
    panel.current?.focus()

    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('keydown', onKey)
      previous?.focus?.()
    }
    // onClose is recreated by callers on every render; open is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  return panel
}

function CloseButton({ onClose }: { onClose: () => void }) {
  return (
    <button
      type="button"
      aria-label="Close"
      onClick={onClose}
      className="shrink-0 rounded-lg p-2 text-gray-400 transition-colors hover:bg-gray-100 hover:text-kPrimary dark:hover:bg-neutral-800 dark:hover:text-white"
    >
      <X className="h-5 w-5" />
    </button>
  )
}

const backdrop = 'fixed inset-0 animate-fade-in bg-kPrimary/40 dark:bg-black/70'

/** Side panel for the detail of one row. Full width on phones. */
export function Drawer({
  open,
  eyebrow,
  title,
  onClose,
  footer,
  children,
}: {
  open: boolean
  eyebrow?: string
  title: string
  onClose: () => void
  footer?: ReactNode
  children: ReactNode
}) {
  const panel = useDialog(open, onClose)
  if (!open) return null

  return (
    <div className="fixed inset-0 z-50 flex justify-end">
      <div className={backdrop} onClick={onClose} aria-hidden="true" />
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        className="relative flex h-full w-full max-w-lg animate-slide-in-right flex-col border-l border-gray-200 bg-white outline-none dark:border-neutral-800 dark:bg-neutral-900"
      >
        <div className="flex h-16 shrink-0 items-center justify-between gap-3 border-b border-gray-200 pl-5 pr-3 dark:border-neutral-800 sm:pl-6">
          <div className="min-w-0">
            {eyebrow && <p className="text-2xs font-semibold uppercase tracking-wider text-gray-400 dark:text-neutral-500">{eyebrow}</p>}
            <h2 className="truncate text-base">{title}</h2>
          </div>
          <CloseButton onClose={onClose} />
        </div>
        <div className="min-h-0 flex-1 space-y-6 overflow-y-auto px-5 py-5 sm:px-6">{children}</div>
        {footer && (
          <div className="flex shrink-0 flex-wrap gap-2 border-t border-gray-200 px-5 py-4 dark:border-neutral-800 sm:px-6">
            {footer}
          </div>
        )}
      </div>
    </div>
  )
}

/** Centered dialog on tablets and desktop, bottom sheet on phones. */
export function Modal({
  open,
  title,
  description,
  size = 'md',
  onClose,
  footer,
  children,
}: {
  open: boolean
  title: string
  description?: string
  size?: 'sm' | 'md'
  onClose: () => void
  footer?: ReactNode
  children?: ReactNode
}) {
  const panel = useDialog(open, onClose)
  if (!open) return null

  return (
    <div className="fixed inset-0 z-50 flex items-end justify-center sm:items-center sm:p-4">
      <div className={backdrop} onClick={onClose} aria-hidden="true" />
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        className={`relative flex max-h-[92dvh] w-full animate-slide-in-up flex-col rounded-t-3xl bg-white outline-none dark:bg-neutral-900 sm:rounded-2xl sm:border sm:border-gray-200 sm:dark:border-neutral-800 ${
          size === 'sm' ? 'sm:max-w-sm' : 'sm:max-w-lg'
        }`}
      >
        <div className="flex items-start justify-between gap-3 pb-1 pl-5 pr-3 pt-4 sm:pl-6">
          <div className="min-w-0 pt-1">
            <h2 className="text-lg">{title}</h2>
            {description && <p className="mt-1 text-sm text-gray-500 dark:text-neutral-400">{description}</p>}
          </div>
          <CloseButton onClose={onClose} />
        </div>
        {children && <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4 sm:px-6">{children}</div>}
        {footer && (
          <div className="flex flex-col-reverse gap-2 border-t border-gray-100 px-5 py-4 dark:border-neutral-800 sm:flex-row sm:justify-end sm:px-6">
            {footer}
          </div>
        )}
      </div>
    </div>
  )
}
