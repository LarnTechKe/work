import type {
  Dashboard,
  Queue,
  WorkerPoolHeartbeat,
  WorkerObservation,
  RetryJob,
  ScheduledJob,
  DeadJob,
  HistoryJob,
  PeriodicSchedule,
  PaginatedResponse,
  EnqueueRequest,
  RedisInfo,
  Job,
  ContextsResponse,
  WorkspaceInfo,
  DatabaseInfo,
  WorkContext,
  ScheduleRequest,
  JobNames,
  CronPreview,
} from './types'

/**
 * The context every scoped request is made against. Held at module level so
 * the switcher can change it in one place rather than threading it through
 * every call site.
 */
let apiContext: WorkContext | null = null

/**
 * Resolves once the first context is set. Scoped requests wait for it, so one
 * made in the instant before the workspace list has loaded is sent against the
 * selected workspace rather than with no workspace at all, which the server
 * refuses for writes.
 */
let contextReady: () => void = () => {}
const contextSet = new Promise<void>((resolve) => {
  contextReady = resolve
})

export function setApiContext(context: WorkContext | null) {
  apiContext = context
  if (context) contextReady()
}

/**
 * Called when the server refuses a read for the context it was sent with: the
 * selection points at a database or namespace this dashboard may not open,
 * typically one remembered from before the server was restricted.
 */
let onContextRefused: ((context: WorkContext) => void) | null = null

export function setContextRefusedHandler(handler: ((context: WorkContext) => void) | null) {
  onContextRefused = handler
}

/** Requests that list workspaces, databases and namespaces carry no context. */
function isScoped(url: string) {
  return !url.startsWith('/api/contexts')
}

function contextHeaders(): Record<string, string> {
  if (!apiContext) return {}
  const headers: Record<string, string> = {
    'X-Work-Workspace': apiContext.workspace,
    'X-Work-DB': String(apiContext.db),
  }
  // Omitted namespace lets the server fall back to the workspace default.
  if (apiContext.namespace) headers['X-Work-Namespace'] = apiContext.namespace
  return headers
}

async function request<T>(url: string, options?: RequestInit): Promise<T> {
  if (isScoped(url) && !apiContext) await contextSet
  const sentWith = isScoped(url) ? apiContext : null
  const res = await fetch(url, {
    ...options,
    headers: {
      'Content-Type': 'application/json',
      ...contextHeaders(),
      ...options?.headers,
    },
  })
  if (!res.ok) {
    const isRead = !options?.method || options.method === 'GET'
    if (res.status === 403 && isRead && sentWith) onContextRefused?.(sentWith)
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error || `Request failed: ${res.status}`)
  }
  return res.json()
}

export const api = {
  getContexts: () =>
    request<ContextsResponse>('/api/contexts').then((r) => r.workspaces as WorkspaceInfo[]),

  getDatabases: (workspace: string) =>
    request<DatabaseInfo[]>(`/api/contexts/${encodeURIComponent(workspace)}/databases`),

  getNamespaces: (workspace: string, db: number) =>
    request<string[]>(
      `/api/contexts/${encodeURIComponent(workspace)}/namespaces?db=${db}`,
    ),

  getDashboard: () => request<Dashboard>('/api/dashboard'),

  getQueues: () => request<Queue[]>('/api/queues'),

  getWorkerPools: () => request<WorkerPoolHeartbeat[]>('/api/worker_pools'),

  getBusyWorkers: () => request<WorkerObservation[]>('/api/busy_workers'),

  getRetryJobs: (page: number) =>
    request<PaginatedResponse<RetryJob>>(`/api/retry_jobs?page=${page}`),

  getScheduledJobs: (page: number) =>
    request<PaginatedResponse<ScheduledJob>>(`/api/scheduled_jobs?page=${page}`),

  getDeadJobs: (page: number) =>
    request<PaginatedResponse<DeadJob>>(`/api/dead_jobs?page=${page}`),

  deleteDeadJob: (diedAt: number, jobId: string) =>
    request(`/api/delete_dead_job/${diedAt}/${encodeURIComponent(jobId)}`, { method: 'POST' }),

  retryDeadJob: (diedAt: number, jobId: string) =>
    request(`/api/retry_dead_job/${diedAt}/${encodeURIComponent(jobId)}`, { method: 'POST' }),

  deleteAllDeadJobs: () =>
    request('/api/delete_all_dead_jobs', { method: 'POST' }),

  retryAllDeadJobs: () =>
    request('/api/retry_all_dead_jobs', { method: 'POST' }),

  deleteScheduledJob: (runAt: number, jobId: string) =>
    request(`/api/delete_scheduled_job/${runAt}/${encodeURIComponent(jobId)}`, { method: 'POST' }),

  deleteRetryJob: (retryAt: number, jobId: string) =>
    request(`/api/delete_retry_job/${retryAt}/${encodeURIComponent(jobId)}`, { method: 'POST' }),

  getPeriodicSchedules: () =>
    request<PeriodicSchedule[]>('/api/periodic_schedules'),

  addPeriodicSchedule: (schedule: ScheduleRequest) =>
    request('/api/periodic_schedules', {
      method: 'POST',
      body: JSON.stringify(schedule),
    }),

  deletePeriodicSchedule: (name: string) =>
    request(`/api/periodic_schedules/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    }),

  enablePeriodicSchedule: (name: string) =>
    request(`/api/periodic_schedules/${encodeURIComponent(name)}/enable`, {
      method: 'POST',
    }),

  disablePeriodicSchedule: (name: string) =>
    request(`/api/periodic_schedules/${encodeURIComponent(name)}/disable`, {
      method: 'POST',
    }),

  runPeriodicSchedule: (name: string) =>
    request<Job>(`/api/periodic_schedules/${encodeURIComponent(name)}/run`, {
      method: 'POST',
    }),

  getJobNames: () => request<JobNames>('/api/job_names'),

  getCronPreview: (spec: string) =>
    request<CronPreview>(`/api/cron_preview?n=3&spec=${encodeURIComponent(spec)}`),

  getHistoryJobs: (page: number, jobName?: string) => {
    const params = new URLSearchParams({ page: String(page) })
    if (jobName) params.set('job_name', jobName)
    return request<PaginatedResponse<HistoryJob>>(`/api/history_jobs?${params}`)
  },

  getHistoryJobByID: (jobId: string) =>
    request<HistoryJob>(`/api/history_jobs/${encodeURIComponent(jobId)}`),

  getRedisInfo: () => request<RedisInfo>('/api/redis_info'),

  enqueueJob: (req: EnqueueRequest) =>
    request<Job>('/api/enqueue', {
      method: 'POST',
      body: JSON.stringify(req),
    }),
}
