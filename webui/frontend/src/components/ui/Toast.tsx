import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'

type ToastTone = 'success' | 'error'
interface ToastItem {
  id: number
  tone: ToastTone
  message: string
}

interface ToastApi {
  success: (message: string) => void
  error: (error: unknown) => void
}

const Ctx = createContext<ToastApi | null>(null)

function describe(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  // What the server says when the row was gone by the time the action arrived,
  // which is routine on a list that workers are draining.
  if (message === 'nothing deleted') return 'That job is no longer in this list. It may have already run.'
  return message
}

/** Flat one-line confirmations for actions that otherwise change nothing visible. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([])
  const nextId = useRef(1)

  const push = useCallback((tone: ToastTone, message: string) => {
    const id = nextId.current++
    setItems((current) => [...current.slice(-2), { id, tone, message }])
    window.setTimeout(() => setItems((current) => current.filter((t) => t.id !== id)), tone === 'error' ? 6000 : 3500)
  }, [])

  const api = useMemo<ToastApi>(
    () => ({
      success: (message) => push('success', message),
      error: (error) => push('error', describe(error)),
    }),
    [push],
  )

  return (
    <Ctx.Provider value={api}>
      {children}
      <div className="pointer-events-none fixed inset-x-0 top-4 z-[60] flex flex-col items-center gap-2 px-4 sm:inset-x-auto sm:right-6 sm:items-end">
        {items.map((item) => (
          <div
            key={item.id}
            role={item.tone === 'error' ? 'alert' : 'status'}
            className={`pointer-events-auto max-w-sm animate-slide-in-up rounded-[14px] px-4 py-3 text-sm font-medium ${
              item.tone === 'error'
                ? 'bg-red-700 text-white'
                : 'bg-kPrimary text-white dark:bg-anchor dark:text-kPrimary'
            }`}
          >
            {item.message}
          </div>
        ))}
      </div>
    </Ctx.Provider>
  )
}

export function useToast() {
  const value = useContext(Ctx)
  if (!value) throw new Error('useToast must be used within a ToastProvider')
  return value
}
