import { Database, Gauge, Key, Lightning, Memory, Target, Timer, Users } from '@phosphor-icons/react'
import { useRedisInfo } from '../hooks/useApi'
import { useWorkspace } from '../context/WorkspaceContext'
import { formatDuration } from '../lib/format'
import PageHeader from './ui/PageHeader'
import StatTile from './ui/StatTile'
import { ErrorState } from './ui/EmptyState'
import { TileSkeleton } from './ui/Skeleton'

export default function RedisInfo() {
  const { data, isLoading, error, refetch } = useRedisInfo()
  const { workspace } = useWorkspace()

  const lookups = data ? data.keyspace_hits + data.keyspace_misses : 0
  const hitRate = data && lookups > 0 ? `${((data.keyspace_hits / lookups) * 100).toFixed(1)}%` : '-'

  return (
    <div className="page-wide">
      <PageHeader title="Redis" description={workspace?.address || 'The server this workspace stores its jobs on.'} />

      {isLoading ? (
        <TileSkeleton count={8} />
      ) : error || !data ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : (
        <div className="space-y-6">
          <section>
            <h2 className="group-label">Server</h2>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
              <StatTile label="Version" value={data.version} icon={Database} />
              <StatTile
                label="Uptime"
                value={formatDuration(data.uptime_seconds)}
                detail={`${data.uptime_seconds.toLocaleString()} seconds`}
                icon={Timer}
              />
              <StatTile label="Connected clients" value={data.connected_clients.toLocaleString()} icon={Users} />
            </div>
          </section>

          <section>
            <h2 className="group-label">Memory and Keys</h2>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
              <StatTile
                label="Memory used"
                value={data.used_memory_human}
                detail={`Peak ${data.used_memory_peak_human}`}
                icon={Memory}
              />
              <StatTile label="Keys in this database" value={data.db_keys.toLocaleString()} icon={Key} />
              <StatTile
                label="Key hit rate"
                value={hitRate}
                detail={`${data.keyspace_hits.toLocaleString()} hits, ${data.keyspace_misses.toLocaleString()} misses`}
                icon={Target}
              />
            </div>
          </section>

          <section>
            <h2 className="group-label">Throughput</h2>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
              <StatTile
                label="Commands per second"
                value={data.instantaneous_ops_per_sec.toLocaleString()}
                icon={Lightning}
              />
              <StatTile
                label="Commands since start"
                value={data.total_commands_processed.toLocaleString()}
                icon={Gauge}
              />
            </div>
          </section>
        </div>
      )}
    </div>
  )
}
