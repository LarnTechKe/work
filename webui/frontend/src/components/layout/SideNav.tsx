import { NavLink } from 'react-router-dom'
import { PaperPlaneTilt } from '@phosphor-icons/react'
import WorkspaceSwitcher from '../WorkspaceSwitcher'
import { groups } from './nav'

export function Brand() {
  return (
    <NavLink to="/" className="flex items-center gap-2.5 rounded-md" aria-label="Enviar home">
      <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-kPrimary text-accent dark:bg-accent dark:text-ink">
        <PaperPlaneTilt weight="fill" className="h-[18px] w-[18px]" aria-hidden="true" />
      </span>
      <span className="text-[15px] font-semibold tracking-tight text-kPrimary dark:text-white">Enviar</span>
    </NavLink>
  )
}

/** Brand, context pickers and navigation. Used fixed on desktop and in a drawer on phones. */
export default function SideNav({ onNavigate }: { onNavigate?: () => void }) {
  return (
    <div className="flex h-full flex-col border-r border-gray-200 bg-white dark:border-neutral-800 dark:bg-neutral-950">
      {/* Same height as the top bar so their bottom borders line up. */}
      <div className="flex h-16 shrink-0 items-center border-b border-gray-200 px-5 dark:border-neutral-800">
        <Brand />
      </div>

      <WorkspaceSwitcher />

      <nav className="min-h-0 flex-1 space-y-4 overflow-y-auto px-3 py-4" aria-label="Main">
        {groups.map((group) => (
          <div key={group.label}>
            <p className="group-label !mb-1 !px-3">{group.label}</p>
            <div className="space-y-0.5">
              {group.items.map((item) => (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.to === '/'}
                  onClick={onNavigate}
                  className={({ isActive }) =>
                    `flex w-full items-center gap-3 rounded-lg px-3 py-2 text-sm transition-colors ${
                      isActive
                        ? 'bg-gray-100 font-semibold text-kPrimary dark:bg-neutral-800 dark:text-white'
                        : 'font-medium text-gray-600 hover:bg-gray-100 hover:text-kPrimary dark:text-neutral-400 dark:hover:bg-neutral-900 dark:hover:text-white'
                    }`
                  }
                >
                  {({ isActive }) => (
                    <>
                      <item.icon weight={isActive ? 'fill' : 'regular'} className="h-5 w-5 shrink-0" aria-hidden="true" />
                      <span className="truncate">{item.label}</span>
                    </>
                  )}
                </NavLink>
              ))}
            </div>
          </div>
        ))}
      </nav>
    </div>
  )
}
