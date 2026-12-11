import type { ReactNode } from 'react'
import type { Icon } from '@phosphor-icons/react'
import EmptyState from '../ui/EmptyState'

interface Column<T> {
  header: string
  accessor: (row: T, index: number) => ReactNode
  /** Right-align numbers and row actions. */
  align?: 'right'
  className?: string
}

interface Props<T> {
  columns: Column<T>[]
  data: T[]
  empty: { icon: Icon; title: string; text?: string }
  rowKey?: (row: T, index: number) => string
  onRowClick?: (row: T, index: number) => void
}

export default function DataTable<T>({ columns, data, empty, rowKey, onRowClick }: Props<T>) {
  if (data.length === 0) {
    return <EmptyState icon={empty.icon} title={empty.title} text={empty.text} />
  }

  return (
    <div className="panel">
      <div className="overflow-x-auto">
        <table className="min-w-full">
          <thead>
            <tr className="border-b border-gray-100 dark:border-neutral-800">
              {columns.map((col, i) => (
                <th
                  key={i}
                  scope="col"
                  className={`whitespace-nowrap px-4 py-2.5 text-2xs font-semibold uppercase tracking-wider text-gray-400 dark:text-neutral-500 ${
                    col.align === 'right' ? 'text-right' : 'text-left'
                  }`}
                >
                  {col.header}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {data.map((row, i) => (
              <tr
                key={rowKey ? rowKey(row, i) : i}
                onClick={onRowClick ? () => onRowClick(row, i) : undefined}
                onKeyDown={
                  onRowClick
                    ? (e) => {
                        if (e.key === 'Enter' && e.target === e.currentTarget) onRowClick(row, i)
                      }
                    : undefined
                }
                tabIndex={onRowClick ? 0 : undefined}
                className={`border-b border-gray-100 transition-colors last:border-b-0 dark:border-neutral-800 ${
                  onRowClick ? 'cursor-pointer hover:bg-gray-50 dark:hover:bg-neutral-800/60' : ''
                }`}
              >
                {columns.map((col, j) => (
                  <td
                    key={j}
                    className={`px-4 py-3 text-sm ${col.align === 'right' ? 'text-right' : ''} ${col.className || ''}`}
                  >
                    {col.accessor(row, i)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

/** The usual first column of a job list: name over id. */
export function JobCell({ name, id }: { name: string; id: string }) {
  return (
    <div className="min-w-0">
      <p className="font-medium">{name}</p>
      <p className="mt-0.5 font-mono text-2xs text-gray-400 dark:text-neutral-500">{id}</p>
    </div>
  )
}

export function ErrorCell({ err }: { err?: string }) {
  if (!err) return <span className="text-gray-300 dark:text-neutral-600">-</span>
  return (
    <span className="block max-w-[260px] truncate text-xs text-red-600 dark:text-red-400" title={err}>
      {err}
    </span>
  )
}

export function Muted({ children, title }: { children: ReactNode; title?: string }) {
  return (
    <span className="whitespace-nowrap text-xs text-gray-500 dark:text-neutral-400" title={title}>
      {children}
    </span>
  )
}
