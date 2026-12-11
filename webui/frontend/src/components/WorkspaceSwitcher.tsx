import type { ReactNode } from 'react'
import { CaretDown } from '@phosphor-icons/react'
import { useWorkspace } from '../context/WorkspaceContext'
import { useDatabases, useNamespaces } from '../hooks/useApi'

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block min-w-0">
      <span className="mb-1 block text-2xs font-semibold uppercase tracking-wider text-gray-400 dark:text-neutral-500">
        {label}
      </span>
      <span className="relative block">
        {children}
        <CaretDown
          className="pointer-events-none absolute right-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-gray-400"
          aria-hidden="true"
        />
      </span>
    </label>
  )
}

const selectClass = 'input-sm appearance-none truncate pr-7 font-medium'

/**
 * Endpoint / database / namespace pickers. Databases and namespaces are
 * discovered from the selected endpoint rather than configured, so a workspace
 * only has to name the connection.
 */
export default function WorkspaceSwitcher() {
  const {
    context,
    workspaces,
    workspace,
    selectWorkspace,
    selectDatabase,
    selectNamespace,
    isLoading,
    error,
  } = useWorkspace()

  const dbSwitchable = workspace?.db_switchable ?? false
  const { data: databases } = useDatabases(dbSwitchable ? context?.workspace : undefined)
  const { data: namespaces } = useNamespaces(context?.workspace, context?.db)

  if (error) {
    return (
      <p className="px-4 py-3 text-xs text-red-600 dark:text-red-400" role="alert">
        Could not load workspaces: {error.message}
      </p>
    )
  }

  if (isLoading || !context) {
    return (
      <div className="space-y-2 px-4 py-3" aria-busy="true" aria-label="Loading workspaces">
        <div className="skeleton h-9 rounded-lg" />
        <div className="skeleton h-9 rounded-lg" />
      </div>
    )
  }

  // The namespace in use may not have been discovered yet (nothing written
  // under it), so make sure it is always present as an option.
  const namespaceOptions = [...(namespaces ?? [])]
  const activeNamespace = context.namespace || workspace?.namespace || ''
  if (activeNamespace && !namespaceOptions.includes(activeNamespace)) {
    namespaceOptions.unshift(activeNamespace)
  }

  return (
    <div className="space-y-2.5 border-b border-gray-200 px-4 py-4 dark:border-neutral-800">
      {workspaces.length > 1 && (
        <Field label="Workspace">
          <select
            className={selectClass}
            value={context.workspace}
            onChange={(e) => selectWorkspace(e.target.value)}
            title={workspace?.address}
          >
            {workspaces.map((ws) => (
              <option key={ws.name} value={ws.name}>
                {ws.name}
              </option>
            ))}
          </select>
        </Field>
      )}

      <Field label="Namespace">
        <select className={selectClass} value={activeNamespace} onChange={(e) => selectNamespace(e.target.value)}>
          {namespaceOptions.map((ns) => (
            <option key={ns} value={ns}>
              {ns}
            </option>
          ))}
        </select>
      </Field>

      <Field label="Database">
        <select
          className={selectClass}
          value={context.db}
          disabled={!dbSwitchable}
          onChange={(e) => selectDatabase(Number(e.target.value))}
          title={
            dbSwitchable
              ? undefined
              : 'This workspace was started with a fixed connection pool, so its database cannot be changed.'
          }
        >
          {(databases ?? [{ db: context.db, keys: 0, expires: 0 }]).map((d) => (
            <option key={d.db} value={d.db}>
              db{d.db}
              {d.keys > 0 ? ` · ${d.keys.toLocaleString()} keys` : ''}
            </option>
          ))}
        </select>
      </Field>

      {workspace?.address && (
        <p className="truncate font-mono text-2xs text-gray-400 dark:text-neutral-500" title={workspace.address}>
          {workspace.address}
        </p>
      )}
    </div>
  )
}
