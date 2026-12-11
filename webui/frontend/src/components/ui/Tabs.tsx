export interface TabItem<T extends string> {
  label: string
  value: T
  count?: number
}

/** Segmented pill tabs. */
export default function Tabs<T extends string>({
  items,
  value,
  onChange,
}: {
  items: TabItem<T>[]
  value: T
  onChange: (value: T) => void
}) {
  return (
    <div className="inline-flex rounded-full bg-gray-100 p-1 dark:bg-neutral-900" role="tablist">
      {items.map((item) => {
        const active = item.value === value
        return (
          <button
            key={item.value}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(item.value)}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded-full px-3.5 py-1.5 text-sm font-medium transition-colors ${
              active
                ? 'bg-white text-kPrimary dark:bg-neutral-800 dark:text-white'
                : 'text-gray-500 hover:text-kPrimary dark:text-neutral-400 dark:hover:text-white'
            }`}
          >
            {item.label}
            {item.count !== undefined && (
              <span className="rounded-full bg-gray-200/70 px-1.5 text-[10px] font-semibold leading-[18px] text-gray-600 dark:bg-neutral-700 dark:text-neutral-300">
                {item.count > 99 ? '99+' : item.count}
              </span>
            )}
          </button>
        )
      })}
    </div>
  )
}
