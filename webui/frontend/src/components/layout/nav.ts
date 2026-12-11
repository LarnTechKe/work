import {
  ArrowsClockwise,
  CalendarDots,
  ClockCounterClockwise,
  Cpu,
  Database,
  House,
  PaperPlaneTilt,
  Skull,
  Stack,
  Timer,
  type Icon,
} from '@phosphor-icons/react'

export interface NavItem {
  to: string
  label: string
  icon: Icon
}

export const groups: { label: string; items: NavItem[] }[] = [
  {
    label: 'Overview',
    items: [{ to: '/', label: 'Dashboard', icon: House }],
  },
  {
    label: 'Jobs',
    items: [
      { to: '/queues', label: 'Queues', icon: Stack },
      { to: '/scheduled', label: 'Scheduled', icon: Timer },
      { to: '/retry', label: 'Retrying', icon: ArrowsClockwise },
      { to: '/dead', label: 'Dead', icon: Skull },
      { to: '/history', label: 'History', icon: ClockCounterClockwise },
    ],
  },
  {
    label: 'System',
    items: [
      { to: '/processes', label: 'Workers', icon: Cpu },
      { to: '/schedules', label: 'Schedules', icon: CalendarDots },
      { to: '/redis', label: 'Redis', icon: Database },
    ],
  },
  {
    label: 'Actions',
    items: [{ to: '/enqueue', label: 'Enqueue a job', icon: PaperPlaneTilt }],
  },
]
