import { CaretLeft, CaretRight } from '@phosphor-icons/react'
import Button from '../ui/Button'
import { plural } from '../../lib/format'

interface Props {
  page: number
  totalItems: number
  pageSize?: number
  onPageChange: (page: number) => void
}

export default function Pagination({ page, totalItems, pageSize = 20, onPageChange }: Props) {
  const totalPages = Math.max(1, Math.ceil(totalItems / pageSize))
  if (totalPages <= 1) return null

  // A window of up to five page numbers around the current one.
  const first = Math.max(1, Math.min(page - 2, totalPages - 4))
  const pages = Array.from({ length: Math.min(5, totalPages) }, (_, i) => first + i)

  return (
    <nav className="mt-4 flex flex-wrap items-center justify-between gap-3" aria-label="Pages">
      <span className="text-xs text-gray-500 dark:text-neutral-400">
        Page {page} of {totalPages} · {plural(totalItems, 'job')}
      </span>
      <div className="flex items-center gap-1">
        <Button
          variant="ghost"
          size="xs"
          icon={CaretLeft}
          iconOnly
          label="Previous page"
          disabled={page <= 1}
          onClick={() => onPageChange(page - 1)}
        />
        {pages.map((p) => (
          <button
            key={p}
            type="button"
            aria-current={p === page ? 'page' : undefined}
            onClick={() => onPageChange(p)}
            className={`h-8 min-w-8 rounded-md px-2 text-xs font-semibold transition-colors ${
              p === page
                ? 'bg-accent/10 text-accent-dark dark:bg-accent/20 dark:text-accent-light'
                : 'text-gray-500 hover:bg-gray-100 hover:text-ink dark:text-neutral-400 dark:hover:bg-neutral-800 dark:hover:text-white'
            }`}
          >
            {p}
          </button>
        ))}
        <Button
          variant="ghost"
          size="xs"
          icon={CaretRight}
          iconOnly
          label="Next page"
          disabled={page >= totalPages}
          onClick={() => onPageChange(page + 1)}
        />
      </div>
    </nav>
  )
}
