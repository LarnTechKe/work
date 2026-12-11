// A small model of the schedules people actually set, so the form can offer
// plain choices and still store a cron expression. Anything it cannot express
// stays as a custom expression.

export type Frequency =
  | { kind: 'minutes'; every: number }
  | { kind: 'hourly'; minute: number }
  | { kind: 'daily'; hour: number; minute: number }
  | { kind: 'weekly'; day: number; hour: number; minute: number }
  | { kind: 'custom'; spec: string }

export const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

export const defaultFrequency: Frequency = { kind: 'hourly', minute: 0 }

export function toSpec(f: Frequency): string {
  switch (f.kind) {
    case 'minutes':
      return f.every <= 1 ? '* * * * *' : `*/${f.every} * * * *`
    case 'hourly':
      return `${f.minute} * * * *`
    case 'daily':
      return `${f.minute} ${f.hour} * * *`
    case 'weekly':
      return `${f.minute} ${f.hour} * * ${f.day}`
    case 'custom':
      return f.spec.trim()
  }
}

const num = /^\d+$/

/** Reads a cron expression back into a frequency, falling back to custom. */
export function fromSpec(spec: string): Frequency {
  const parts = spec.trim().split(/\s+/)
  if (parts.length === 5) {
    const [min, hour, dom, month, dow] = parts
    const rest = dom === '*' && month === '*'
    if (rest && dow === '*' && hour === '*') {
      if (min === '*') return { kind: 'minutes', every: 1 }
      const step = /^\*\/(\d+)$/.exec(min)
      if (step && +step[1] >= 1 && +step[1] <= 59) return { kind: 'minutes', every: +step[1] }
      if (num.test(min) && +min <= 59) return { kind: 'hourly', minute: +min }
    }
    if (rest && num.test(min) && +min <= 59 && num.test(hour) && +hour <= 23) {
      if (dow === '*') return { kind: 'daily', hour: +hour, minute: +min }
      if (num.test(dow) && +dow <= 7) return { kind: 'weekly', day: +dow % 7, hour: +hour, minute: +min }
    }
  }
  return { kind: 'custom', spec: spec.trim() }
}

const pad = (n: number) => String(n).padStart(2, '0')

/** "Every 5 minutes", "Every day at 02:00 UTC". Empty for custom expressions. */
export function describe(spec: string, zone = ''): string {
  const f = fromSpec(spec)
  const at = (h: number, m: number) => `${pad(h)}:${pad(m)}${zone ? ` ${zone}` : ''}`
  switch (f.kind) {
    case 'minutes':
      return f.every === 1 ? 'Every minute' : `Every ${f.every} minutes`
    case 'hourly':
      return f.minute === 0 ? 'Every hour' : `Every hour at :${pad(f.minute)}`
    case 'daily':
      return `Every day at ${at(f.hour, f.minute)}`
    case 'weekly':
      return `Every ${weekdays[f.day]} at ${at(f.hour, f.minute)}`
    case 'custom':
      return ''
  }
}

/** "02:30" for a time input. */
export function timeValue(hour: number, minute: number): string {
  return `${pad(hour)}:${pad(minute)}`
}

export function parseTime(value: string): { hour: number; minute: number } {
  const [h, m] = value.split(':').map((v) => parseInt(v, 10))
  return { hour: Number.isFinite(h) ? h : 0, minute: Number.isFinite(m) ? m : 0 }
}
