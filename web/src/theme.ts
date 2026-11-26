import { useCallback, useEffect, useState } from 'react'

// Keep STORAGE_KEY and the theme ids in sync with the inline script in index.html.
export const STORAGE_KEY = 'kkf-theme'

export const THEMES = [
  { id: 'system', label: 'System' },
  { id: 'light', label: 'Light' },
  { id: 'dark', label: 'Dark' },
  { id: 'solarized-light', label: 'Solarized Light' },
  { id: 'solarized-dark', label: 'Solarized Dark' },
  { id: 'nord', label: 'Nord' },
  { id: 'high-contrast', label: 'High Contrast' },
] as const

export type ThemePref = (typeof THEMES)[number]['id']

const darkQuery = () => window.matchMedia('(prefers-color-scheme: dark)')

function readPref(): ThemePref {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    if (v && THEMES.some(t => t.id === v)) return v as ThemePref
  } catch {
    // localStorage unavailable (private mode etc.)
  }
  return 'system'
}

function resolve(pref: ThemePref): string {
  if (pref !== 'system') return pref
  return darkQuery().matches ? 'dark' : 'light'
}

function apply(pref: ThemePref) {
  document.documentElement.setAttribute('data-theme', resolve(pref))
}

export function useTheme() {
  const [pref, setPrefState] = useState<ThemePref>(readPref)

  useEffect(() => {
    apply(pref)
    if (pref !== 'system') return
    const mq = darkQuery()
    const onChange = () => apply('system')
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [pref])

  const setPref = useCallback((next: ThemePref) => {
    try {
      localStorage.setItem(STORAGE_KEY, next)
    } catch {
      // ignore
    }
    setPrefState(next)
  }, [])

  return { pref, setPref }
}
