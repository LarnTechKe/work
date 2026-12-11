import { useCallback, useEffect, useSyncExternalStore } from 'react'

const STORAGE_KEY = 'theme'

type Mode = 'light' | 'dark' | 'system'

function readMode(): Mode {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    return stored === 'light' || stored === 'dark' ? stored : 'system'
  } catch {
    return 'system'
  }
}

const media = window.matchMedia('(prefers-color-scheme: dark)')
const listeners = new Set<() => void>()
let mode = readMode()

function isDark() {
  return mode === 'system' ? media.matches : mode === 'dark'
}

function emit() {
  listeners.forEach((l) => l())
}

// Follow the OS while the user has not chosen for themselves.
media.addEventListener('change', emit)

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

/** Light or dark, following the OS until the user picks one. */
export function useTheme() {
  const dark = useSyncExternalStore(subscribe, isDark)

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute('content', dark ? '#0B0C13' : '#F7F7FB')
  }, [dark])

  const toggle = useCallback(() => {
    mode = isDark() ? 'light' : 'dark'
    try {
      localStorage.setItem(STORAGE_KEY, mode)
    } catch {
      // Storage blocked: the choice lasts for this tab.
    }
    emit()
  }, [])

  return { dark, toggle }
}
