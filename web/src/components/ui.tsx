import { ReactNode } from 'react'
import { absoluteTime, isWorking, stateTone, timeAgo } from '../format'

export function StateBadge({ state }: { state: string }) {
  const working = isWorking(state)
  return (
    <span className={`badge tone-${stateTone(state)}${working ? ' is-active' : ''}`}>
      <span className="badge-dot" aria-hidden="true" />
      {state}
    </span>
  )
}

export function SourceTag({ source }: { source: string }) {
  return source === 'pr'
    ? <span className="tag tag-pr" title="Started from a GitHub PR">PR</span>
    : <span className="tag tag-asana" title="Discovered from Asana">Asana</span>
}

export function RelTime({ iso, now }: { iso: string; now: number }) {
  const abs = absoluteTime(iso)
  return (
    <time dateTime={iso} title={abs} className="nowrap">
      {timeAgo(iso, now)}
    </time>
  )
}

export function ExtLink({ href, children, label }: { href: string; children: ReactNode; label?: string }) {
  return (
    <a
      className="ext-link"
      href={href}
      target="_blank"
      rel="noreferrer"
      aria-label={label}
      onClick={e => e.stopPropagation()}
    >
      {children}
      <svg width="10" height="10" viewBox="0 0 12 12" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M4.5 2.5h-2v7h7v-2M7 2.5h2.5V5M9.5 2.5 5.5 6.5" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </a>
  )
}

export function EmptyState({ icon, title, children }: { icon: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      <div className="empty-icon" aria-hidden="true">{icon}</div>
      <div className="empty-title">{title}</div>
      {children && <div>{children}</div>}
    </div>
  )
}

export function Notice({ tone, title, children, action }: {
  tone: 'critical' | 'warning' | 'info' | 'good'
  title: string
  children?: ReactNode
  action?: ReactNode
}) {
  return (
    <div className={`notice tone-${tone}`} role={tone === 'critical' ? 'alert' : undefined}>
      <div className="notice-body">
        <div className="notice-title">{title}</div>
        {children}
      </div>
      {action}
    </div>
  )
}
