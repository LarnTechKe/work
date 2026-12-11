import { useWorkspace } from '../context/WorkspaceContext'
import { useDatabases, useNamespaces } from '../hooks/useApi'

const selectClass =
  'w-full appearance-none rounded-lg border border-gray-200 bg-white px-2.5 py-1.5 pr-7 ' +
  'text-[12px] font-medium text-gray-700 cursor-pointer ' +
  'focus:outline-none focus:ring-2 focus:ring-indigo-500/20 focus:border-indigo-500 ' +
  'disabled:opacity-50 disabled:cursor-not-allowed ' +
  'dark:bg-gray-800 dark:border-gray-700 dark:text-gray-200 ' +
  'dark:focus:ring-indigo-400/20 dark:focus:border-indigo-400 transition-colors'

const labelClass =
  'block text-[10px] font-semibold uppercase tracking-wider text-gray-400 dark:text-gray-500 mb-1'

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <span className={labelClass}>{label}</span>
      <div className="relative">
        {children}
        <span className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-[9px] text-gray-400">
          ▼
        </span>
      </div>
    </div>
  )
}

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
      <div className="px-4 py-3 text-[11px] text-red-600 dark:text-red-400">
        Could not load workspaces: {error.message}
      </div>
    )
  }

  if (isLoading || !context) {
    return (
      <div className="px-4 py-3 text-[11px] text-gray-400 dark:text-gray-500">
        Loading workspaces…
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
    <div className="px-4 py-3 space-y-2.5 border-b border-gray-100 dark:border-gray-800">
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

      <div className="grid grid-cols-2 gap-2">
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
                {d.keys > 0 ? ` · ${d.keys.toLocaleString()}` : ''}
              </option>
            ))}
          </select>
        </Field>

        <Field label="Namespace">
          <select
            className={selectClass}
            value={activeNamespace}
            onChange={(e) => selectNamespace(e.target.value)}
          >
            {namespaceOptions.map((ns) => (
              <option key={ns} value={ns}>
                {ns}
              </option>
            ))}
          </select>
        </Field>
      </div>

      {workspace?.address && (
        <p className="truncate text-[10px] text-gray-400 dark:text-gray-500" title={workspace.address}>
          {workspace.address}
        </p>
      )}
    </div>
  )
}
