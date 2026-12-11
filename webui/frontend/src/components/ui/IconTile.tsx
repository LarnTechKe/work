import type { Icon } from '@phosphor-icons/react'
import type { Tone } from './Pill'

const tones: Record<Tone | 'brand', string> = {
  neutral: 'bg-gray-100 text-gray-500 dark:bg-neutral-800 dark:text-neutral-300',
  success: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
  warning: 'bg-amber-500/10 text-amber-600 dark:text-amber-400',
  error: 'bg-red-500/10 text-red-600 dark:text-red-400',
  info: 'bg-sky-500/10 text-sky-600 dark:text-sky-400',
  brand: 'bg-kPrimary text-white dark:bg-accent dark:text-ink',
}
const sizes = { sm: 'h-8 w-8', md: 'h-10 w-10' }
const iconSizes = { sm: 'h-4 w-4', md: 'h-[18px] w-[18px]' }

/** Rounded square holding an icon. */
export default function IconTile({
  icon: IconComponent,
  tone = 'neutral',
  size = 'md',
}: {
  icon: Icon
  tone?: Tone | 'brand'
  size?: 'sm' | 'md'
}) {
  return (
    <div className={`flex shrink-0 items-center justify-center rounded-xl ${sizes[size]} ${tones[tone]}`}>
      <IconComponent className={iconSizes[size]} aria-hidden="true" />
    </div>
  )
}
