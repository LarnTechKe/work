/** Placeholder rows shaped like a list, shown while the first load is in flight. */
export function ListSkeleton({ rows = 5 }: { rows?: number }) {
  return (
    <div className="panel" aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="row">
          <div className="flex-1 space-y-2">
            <div className="skeleton h-3.5 w-2/5" />
            <div className="skeleton h-3 w-1/4" />
          </div>
          <div className="skeleton h-3.5 w-14" />
        </div>
      ))}
    </div>
  )
}

export function TileSkeleton({ count = 6 }: { count?: number }) {
  return (
    <div className="grid grid-cols-2 gap-3 md:grid-cols-3" aria-busy="true" aria-label="Loading">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="skeleton h-[104px] rounded-xl" />
      ))}
    </div>
  )
}
