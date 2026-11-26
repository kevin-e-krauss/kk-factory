import { useEffect, useState } from 'react'
import { TaskRun } from './api'

export type Tone = 'good' | 'warning' | 'critical' | 'info' | 'neutral'

export const ACTIVE_STATES = ['discovered', 'inspecting', 'implementing', 'reviewing', 'publishing', 'monitoring']

export const STATE_TONE: Record<string, Tone> = {
  discovered:   'neutral',
  inspecting:   'info',
  implementing: 'info',
  reviewing:    'info',
  publishing:   'info',
  monitoring:   'info',
  done:         'good',
  failed:       'critical',
  paused:       'warning',
}

export function stateTone(state: string): Tone {
  return STATE_TONE[state] ?? 'neutral'
}

// States where the orchestrator is actively doing work (animated indicator).
export function isWorking(state: string): boolean {
  return ['inspecting', 'implementing', 'reviewing', 'publishing'].includes(state)
}

export function isRetryable(state: string): boolean {
  return state === 'failed' || state === 'paused'
}

function parse(iso: string): Date | null {
  if (!iso) return null
  const d = new Date(iso)
  if (isNaN(d.getTime()) || d.getFullYear() < 2000) return null
  return d
}

export function timeAgo(iso: string, now = Date.now()): string {
  const d = parse(iso)
  if (!d) return '—'
  const s = Math.max(0, Math.floor((now - d.getTime()) / 1000))
  if (s < 10) return 'just now'
  if (s < 60) return `${s}s ago`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ago`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h}h ago`
  const days = Math.floor(h / 24)
  if (days < 30) return `${days}d ago`
  return d.toLocaleDateString()
}

export function absoluteTime(iso: string): string {
  const d = parse(iso)
  return d ? d.toLocaleString() : ''
}

// Re-render periodically so relative times stay fresh.
export function useNow(intervalMs = 30_000): number {
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), intervalMs)
    return () => clearInterval(id)
  }, [intervalMs])
  return now
}

export function prUrl(t: TaskRun): string | null {
  if (!t.pr_number || !t.repo) return null
  return `https://github.com/${t.repo}/pull/${t.pr_number}`
}
