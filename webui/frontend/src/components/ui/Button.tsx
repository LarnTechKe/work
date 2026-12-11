import type { ButtonHTMLAttributes, ReactNode } from 'react'
import { Link } from 'react-router-dom'
import type { Icon } from '@phosphor-icons/react'

// Flat buttons. Primary is navy in light mode and green with near-black text
// in dark mode (white on the green fails contrast).
type Variant = 'primary' | 'accent' | 'outline' | 'ghost' | 'danger' | 'danger-ghost'
type Size = 'xs' | 'sm' | 'md'

const sizes: Record<Size, string> = {
  xs: 'h-8 px-3 text-xs gap-1.5 rounded-lg',
  sm: 'h-9 px-3.5 text-sm gap-1.5 rounded-lg',
  md: 'h-10 px-4 text-sm gap-2 rounded-xl',
}
const iconOnlySizes: Record<Size, string> = {
  xs: 'h-8 w-8 rounded-lg',
  sm: 'h-9 w-9 rounded-lg',
  md: 'h-10 w-10 rounded-xl',
}
const variants: Record<Variant, string> = {
  primary: 'bg-kPrimary text-white hover:bg-kPrimary/90 dark:bg-accent dark:text-ink dark:hover:bg-accent/90',
  accent: 'bg-accent text-ink hover:bg-accent/90',
  outline:
    'border border-gray-200 bg-white text-kPrimary hover:bg-gray-50 dark:border-neutral-700 dark:bg-neutral-900 dark:text-white dark:hover:bg-neutral-800',
  ghost: 'text-kPrimary hover:bg-kPrimary/5 dark:text-neutral-200 dark:hover:bg-neutral-800',
  danger: 'bg-red-600 text-white hover:bg-red-700',
  'danger-ghost': 'text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-500/10',
}

interface Props extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  variant?: Variant
  size?: Size
  icon?: Icon
  /** Square button showing only the icon; `label` names it for screen readers. */
  iconOnly?: boolean
  label?: string
  loading?: boolean
  /** Renders a router link instead of a button. */
  to?: string
  children?: ReactNode
}

export default function Button({
  variant = 'primary',
  size = 'md',
  icon: IconComponent,
  iconOnly,
  label,
  loading,
  to,
  className = '',
  children,
  disabled,
  type = 'button',
  ...rest
}: Props) {
  const classes = [
    'inline-flex shrink-0 items-center justify-center whitespace-nowrap font-semibold transition-colors',
    'disabled:cursor-not-allowed disabled:opacity-50',
    iconOnly ? iconOnlySizes[size] : sizes[size],
    variants[variant],
    className,
  ].join(' ')

  const content = loading ? (
    <span className="flex items-center gap-1" aria-hidden="true">
      {[0, 1, 2].map((i) => (
        <span
          key={i}
          className="h-1.5 w-1.5 animate-bounce rounded-full bg-current"
          style={{ animationDelay: `${i * 0.15}s` }}
        />
      ))}
    </span>
  ) : (
    <>
      {IconComponent && <IconComponent className={size === 'xs' ? 'h-3.5 w-3.5' : 'h-[18px] w-[18px]'} aria-hidden="true" />}
      {!iconOnly && children}
    </>
  )

  if (to) {
    return (
      <Link to={to} className={classes} aria-label={iconOnly ? label : undefined}>
        {content}
      </Link>
    )
  }

  return (
    <button
      type={type}
      className={classes}
      disabled={disabled || loading}
      aria-label={iconOnly ? label : undefined}
      title={iconOnly ? label : undefined}
      {...rest}
    >
      {content}
    </button>
  )
}
