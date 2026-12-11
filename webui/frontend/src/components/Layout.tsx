import { useEffect, useState } from 'react'
import { Outlet, useLocation } from 'react-router-dom'
import { List } from '@phosphor-icons/react'
import { useWorkspace } from '../context/WorkspaceContext'
import SideNav, { Brand } from './layout/SideNav'
import ThemeToggle from './ui/ThemeToggle'

/** Which context the page is showing, so it is never ambiguous whose jobs these are. */
function ContextTrail() {
  const { context, workspace } = useWorkspace()
  if (!context) return null
  const namespace = context.namespace || workspace?.namespace || ''

  return (
    <p className="min-w-0 truncate text-sm text-gray-500 dark:text-neutral-400">
      <span className="font-semibold text-kPrimary dark:text-white">{context.workspace}</span>
      <span className="mx-2 text-gray-300 dark:text-neutral-700" aria-hidden="true">/</span>
      {namespace}
      <span className="mx-2 text-gray-300 dark:text-neutral-700" aria-hidden="true">/</span>
      db{context.db}
    </p>
  )
}

export default function Layout() {
  const location = useLocation()
  const [menuOpen, setMenuOpen] = useState(false)

  // Following a link closes the phone menu.
  useEffect(() => setMenuOpen(false), [location.pathname])

  return (
    <div className="flex h-dvh overflow-hidden bg-gray-50 dark:bg-neutral-950">
      <aside className="fixed inset-y-0 z-30 hidden w-64 flex-col md:flex">
        <SideNav />
      </aside>

      {menuOpen && (
        <div className="fixed inset-0 z-40 md:hidden">
          <div
            className="fixed inset-0 animate-fade-in bg-kPrimary/40 dark:bg-black/70"
            onClick={() => setMenuOpen(false)}
            aria-hidden="true"
          />
          <div className="relative h-full w-72 max-w-[85vw] animate-slide-in-left">
            <SideNav onNavigate={() => setMenuOpen(false)} />
          </div>
        </div>
      )}

      <div className="flex min-h-0 w-full min-w-0 flex-1 flex-col md:ml-64">
        <header className="sticky top-0 z-20 shrink-0 border-b border-gray-200 bg-white dark:border-neutral-800 dark:bg-neutral-950">
          <div className="flex h-16 items-center gap-3 px-4 sm:px-6">
            <button
              type="button"
              aria-label="Open menu"
              onClick={() => setMenuOpen(true)}
              className="-ml-2 rounded-lg p-2 text-kPrimary hover:bg-gray-100 dark:text-white dark:hover:bg-neutral-800 md:hidden"
            >
              <List className="h-6 w-6" />
            </button>
            <div className="md:hidden">
              <Brand />
            </div>
            <div className="hidden min-w-0 md:block">
              <ContextTrail />
            </div>
            <div className="ml-auto flex shrink-0 items-center gap-3">
              <span
                className="hidden items-center gap-2 text-xs text-gray-500 dark:text-neutral-400 sm:flex"
                title="Every page refreshes on its own every 5 seconds."
              >
                <span className="relative flex h-2 w-2">
                  <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-accent opacity-60" />
                  <span className="relative inline-flex h-2 w-2 rounded-full bg-accent" />
                </span>
                Live
              </span>
              <ThemeToggle />
            </div>
          </div>
          <div className="border-t border-gray-100 px-4 py-2 dark:border-neutral-800 md:hidden">
            <ContextTrail />
          </div>
        </header>

        <main className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden pb-8">
          <Outlet />
        </main>
      </div>
    </div>
  )
}
