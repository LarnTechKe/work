import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import { useScopeKey, useWorkspace } from '../context/WorkspaceContext'

/**
 * Every data query below is keyed by the active (workspace, db, namespace) and
 * held until that context is known, so switching context swaps the data rather
 * than showing the previous workspace's rows while a refetch is in flight.
 */
function useScope() {
  const scope = useScopeKey()
  const { context } = useWorkspace()
  return { scope, enabled: !!context }
}

/** Invalidates only the queries belonging to the active context. */
function useScopedInvalidate() {
  const qc = useQueryClient()
  const scope = useScopeKey()
  return (...names: string[]) => {
    for (const name of names) {
      qc.invalidateQueries({ queryKey: [...scope, name] })
    }
  }
}

export function useDashboard() {
  const { scope, enabled } = useScope()
  return useQuery({ queryKey: [...scope, 'dashboard'], queryFn: api.getDashboard, enabled })
}

export function useQueues() {
  const { scope, enabled } = useScope()
  return useQuery({ queryKey: [...scope, 'queues'], queryFn: api.getQueues, enabled })
}

export function useWorkerPools() {
  const { scope, enabled } = useScope()
  return useQuery({ queryKey: [...scope, 'workerPools'], queryFn: api.getWorkerPools, enabled })
}

export function useBusyWorkers() {
  const { scope, enabled } = useScope()
  return useQuery({ queryKey: [...scope, 'busyWorkers'], queryFn: api.getBusyWorkers, enabled })
}

export function useRetryJobs(page: number) {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'retryJobs', page],
    queryFn: () => api.getRetryJobs(page),
    enabled,
  })
}

export function useScheduledJobs(page: number) {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'scheduledJobs', page],
    queryFn: () => api.getScheduledJobs(page),
    enabled,
  })
}

export function useDeadJobs(page: number) {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'deadJobs', page],
    queryFn: () => api.getDeadJobs(page),
    enabled,
  })
}

export function usePeriodicSchedules() {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'periodicSchedules'],
    queryFn: api.getPeriodicSchedules,
    enabled,
    refetchInterval: 30000,
  })
}

export function useDeleteDeadJob() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: ({ diedAt, jobId }: { diedAt: number; jobId: string }) =>
      api.deleteDeadJob(diedAt, jobId),
    onSuccess: () => invalidate('deadJobs', 'dashboard'),
  })
}

export function useRetryDeadJob() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: ({ diedAt, jobId }: { diedAt: number; jobId: string }) =>
      api.retryDeadJob(diedAt, jobId),
    onSuccess: () => invalidate('deadJobs', 'dashboard'),
  })
}

export function useDeleteAllDeadJobs() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: api.deleteAllDeadJobs,
    onSuccess: () => invalidate('deadJobs', 'dashboard'),
  })
}

export function useRetryAllDeadJobs() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: api.retryAllDeadJobs,
    onSuccess: () => invalidate('deadJobs', 'dashboard'),
  })
}

export function useDeleteScheduledJob() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: ({ runAt, jobId }: { runAt: number; jobId: string }) =>
      api.deleteScheduledJob(runAt, jobId),
    onSuccess: () => invalidate('scheduledJobs', 'dashboard'),
  })
}

export function useDeleteRetryJob() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: ({ retryAt, jobId }: { retryAt: number; jobId: string }) =>
      api.deleteRetryJob(retryAt, jobId),
    onSuccess: () => invalidate('retryJobs', 'dashboard'),
  })
}

export function useAddPeriodicSchedule() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: api.addPeriodicSchedule,
    onSuccess: () => invalidate('periodicSchedules', 'scheduledJobs', 'dashboard'),
  })
}

export function useDeletePeriodicSchedule() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: api.deletePeriodicSchedule,
    onSuccess: () => invalidate('periodicSchedules', 'scheduledJobs', 'dashboard'),
  })
}

export function useRunPeriodicSchedule() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: api.runPeriodicSchedule,
    onSuccess: () => invalidate('queues', 'dashboard', 'historyJobs'),
  })
}

/** The jobs live workers in this namespace handle. */
export function useJobNames() {
  const { scope, enabled } = useScope()
  return useQuery({ queryKey: [...scope, 'jobNames'], queryFn: api.getJobNames, enabled, refetchInterval: 30000 })
}

/** The next runs of a cron expression, or the reason it is not valid. */
export function useCronPreview(spec: string) {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'cronPreview', spec],
    queryFn: () => api.getCronPreview(spec),
    enabled: enabled && spec.trim() !== '',
    retry: false,
    staleTime: 20000,
  })
}

export function useTogglePeriodicSchedule() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: ({ name, enabled }: { name: string; enabled: boolean }) =>
      enabled ? api.enablePeriodicSchedule(name) : api.disablePeriodicSchedule(name),
    onSuccess: () => invalidate('periodicSchedules', 'scheduledJobs', 'dashboard'),
  })
}

export function useHistoryJobs(page: number, jobName?: string) {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'historyJobs', page, jobName],
    queryFn: () => api.getHistoryJobs(page, jobName),
    enabled,
  })
}

export function useHistoryJobByID(jobId: string | null) {
  const { scope, enabled } = useScope()
  return useQuery({
    queryKey: [...scope, 'historyJob', jobId],
    queryFn: () => api.getHistoryJobByID(jobId!),
    enabled: enabled && !!jobId,
  })
}

export function useRedisInfo() {
  const { scope, enabled } = useScope()
  return useQuery({ queryKey: [...scope, 'redisInfo'], queryFn: api.getRedisInfo, enabled })
}

export function useEnqueueJob() {
  const invalidate = useScopedInvalidate()
  return useMutation({
    mutationFn: api.enqueueJob,
    onSuccess: () => invalidate('queues', 'dashboard'),
  })
}

/** Databases available on a workspace's endpoint, with their key counts. */
export function useDatabases(workspace: string | undefined) {
  return useQuery({
    queryKey: ['databases', workspace],
    queryFn: () => api.getDatabases(workspace!),
    enabled: !!workspace,
    // Key counts drift, but not fast enough to be worth the default 5s poll.
    refetchInterval: 30000,
  })
}

/** Work namespaces discovered inside one database of a workspace. */
export function useNamespaces(workspace: string | undefined, db: number | undefined) {
  return useQuery({
    queryKey: ['namespaces', workspace, db],
    queryFn: () => api.getNamespaces(workspace!, db!),
    enabled: !!workspace && db !== undefined && db >= 0,
    refetchInterval: 30000,
  })
}
