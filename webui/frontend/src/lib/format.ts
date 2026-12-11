/** "5m ago" for the past, "in 5m" for the future. Epoch is in seconds. */
export function timeAgo(epoch: number | undefined | null): string {
  if (!epoch) return '-'
  const diff = Math.floor(Date.now() / 1000 - epoch)
  const abs = Math.abs(diff)
  const span =
    abs < 60 ? `${abs}s` : abs < 3600 ? `${Math.floor(abs / 60)}m` : abs < 86400 ? `${Math.floor(abs / 3600)}h` : `${Math.floor(abs / 86400)}d`
  return diff < 0 ? `in ${span}` : `${span} ago`
}

export function formatTime(epoch: number | undefined | null): string {
  if (!epoch) return '-'
  return new Date(epoch * 1000).toLocaleString()
}

/** How long a duration in seconds is, e.g. "2m 5s". */
export function formatDuration(seconds: number): string {
  if (seconds <= 0) return '-'
  if (seconds < 60) return `${seconds}s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ${seconds % 60}s`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`
  return `${Math.floor(seconds / 86400)}d ${Math.floor((seconds % 86400) / 3600)}h`
}

/** "1 job", "2 jobs". */
export function plural(n: number, word: string, many = `${word}s`): string {
  return `${n.toLocaleString()} ${n === 1 ? word : many}`
}

export function prettyJSON(value: unknown): string {
  if (typeof value === 'string') {
    try {
      return JSON.stringify(JSON.parse(value), null, 2)
    } catch {
      return value
    }
  }
  return JSON.stringify(value, null, 2)
}
