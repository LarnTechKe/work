import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, setApiContext, setContextRefusedHandler } from '../api/client'
import type { WorkspaceInfo, WorkContext } from '../api/types'

const STORAGE_KEY = 'work.context'

type WorkspaceContextValue = {
  /** The context every API call is made against, or null before workspaces load. */
  context: WorkContext | null
  workspaces: WorkspaceInfo[]
  workspace: WorkspaceInfo | null
  /** Switch endpoint. Resets db and namespace to that workspace's defaults. */
  selectWorkspace: (name: string) => void
  /** Switch database. Namespace is cleared, since it may not exist in the new db. */
  selectDatabase: (db: number) => void
  selectNamespace: (namespace: string) => void
  isLoading: boolean
  error: Error | null
}

const Ctx = createContext<WorkspaceContextValue | null>(null)

function readStored(): WorkContext | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (typeof parsed?.workspace !== 'string' || typeof parsed?.db !== 'number') return null
    return parsed as WorkContext
  } catch {
    return null
  }
}

const LINK_PARAMS = ['workspace', 'db', 'ns'] as const

/**
 * A context named in the page URL, e.g. `/?workspace=prod&db=1&ns=billing`.
 * The parameters match the ones the API accepts, so a link can open the UI on
 * a specific namespace. Any subset may be given.
 */
function readLink(): Partial<WorkContext> | null {
  const params = new URLSearchParams(window.location.search)
  const link: Partial<WorkContext> = {}
  const workspace = params.get('workspace')
  if (workspace) link.workspace = workspace
  const db = params.get('db')
  if (db !== null && /^\d+$/.test(db)) link.db = Number(db)
  const namespace = params.get('ns')
  if (namespace) link.namespace = namespace
  return Object.keys(link).length ? link : null
}

/** Drop the link parameters once adopted, so a reload keeps later switches. */
function clearLink() {
  const url = new URL(window.location.href)
  LINK_PARAMS.forEach((name) => url.searchParams.delete(name))
  window.history.replaceState(window.history.state, '', url)
}

function defaultContext(ws: WorkspaceInfo): WorkContext {
  return { workspace: ws.name, db: ws.db, namespace: ws.namespace }
}

export function WorkspaceProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const [context, setContext] = useState<WorkContext | null>(null)

  const {
    data: workspaces,
    isLoading,
    error,
  } = useQuery({
    queryKey: ['contexts'],
    queryFn: api.getContexts,
    // The workspace list is fixed at server startup, so polling it is waste.
    refetchInterval: false,
    staleTime: Infinity,
  })

  // Adopt the linked or stored context once workspaces are known, falling back
  // to the first workspace when the stored one is gone from the config.
  useEffect(() => {
    if (!workspaces?.length || context) return
    const stored = readStored()
    const match = stored && workspaces.find((w) => w.name === stored.workspace)
    let next = match ? stored : defaultContext(workspaces[0])

    // A link in the URL outranks the remembered selection. Naming a workspace
    // or database starts from that one's defaults, as the switcher does.
    const link = readLink()
    if (link) {
      const linked = link.workspace && workspaces.find((w) => w.name === link.workspace)
      if (linked) next = defaultContext(linked)
      if (link.db !== undefined && link.db !== next.db) next = { ...next, db: link.db, namespace: '' }
      if (link.namespace) next = { ...next, namespace: link.namespace }
      clearLink()
    }

    setContext(next)
  }, [workspaces, context])

  // Keep the API client and localStorage in step with the selection. This runs
  // before children render their queries, so no request goes out uncontexted.
  useMemo(() => {
    setApiContext(context)
  }, [context])

  useEffect(() => {
    if (!context) return
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(context))
    } catch {
      // Private browsing or a full quota — the selection just won't persist.
    }
  }, [context])

  const change = useCallback(
    (next: WorkContext) => {
      setContext(next)
      // Data from the previous context is meaningless under the new one, so
      // drop it rather than letting stale rows show through the refetch.
      queryClient.removeQueries({ queryKey: ['scoped'] })
    },
    [queryClient],
  )

  // A selection the server refuses, such as a database remembered from before
  // the dashboard was restricted to its configured namespaces, would leave
  // every page showing an error. Fall back to the workspace's own database and
  // namespace. A refusal while already on those is left for the page to show.
  useEffect(() => {
    setContextRefusedHandler((refused) => {
      if (!context || !workspaces) return
      if (refused.workspace !== context.workspace || refused.db !== context.db || refused.namespace !== context.namespace) return
      const ws = workspaces.find((w) => w.name === refused.workspace)
      if (!ws) return
      const fallback = defaultContext(ws)
      if (fallback.db === context.db && (context.namespace === '' || fallback.namespace === context.namespace)) return
      change(fallback)
    })
    return () => setContextRefusedHandler(null)
  }, [context, workspaces, change])

  const selectWorkspace = useCallback(
    (name: string) => {
      const ws = workspaces?.find((w) => w.name === name)
      if (ws) change(defaultContext(ws))
    },
    [workspaces, change],
  )

  const selectDatabase = useCallback(
    (db: number) => {
      if (!context) return
      // A namespace is scoped to its database; let the server pick the
      // workspace default until the user chooses one that exists here.
      change({ ...context, db, namespace: '' })
    },
    [context, change],
  )

  const selectNamespace = useCallback(
    (namespace: string) => {
      if (!context) return
      change({ ...context, namespace })
    },
    [context, change],
  )

  const value = useMemo<WorkspaceContextValue>(
    () => ({
      context,
      workspaces: workspaces ?? [],
      workspace: workspaces?.find((w) => w.name === context?.workspace) ?? null,
      selectWorkspace,
      selectDatabase,
      selectNamespace,
      isLoading,
      error: (error as Error) ?? null,
    }),
    [context, workspaces, selectWorkspace, selectDatabase, selectNamespace, isLoading, error],
  )

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useWorkspace() {
  const value = useContext(Ctx)
  if (!value) throw new Error('useWorkspace must be used within a WorkspaceProvider')
  return value
}

/**
 * The prefix every context-dependent query key carries, so switching context
 * swaps data instead of showing the previous workspace's rows.
 */
export function useScopeKey(): [string, string, number, string] {
  const { context } = useWorkspace()
  return ['scoped', context?.workspace ?? '', context?.db ?? -1, context?.namespace ?? '']
}
