import { useEffect, useState, useCallback, ReactNode } from 'react'
import { TaskRun, AuditEvent, getTask, listTaskEvents } from '../api'
import { absoluteTime, isRetryable, prUrl, timeAgo, useNow } from '../format'
import PhaseBar from './PhaseBar'
import AuditTimeline from './AuditTimeline'
import { RetryButton } from './JobList'
import { EmptyState, ExtLink, Notice, SourceTag, StateBadge } from './ui'
import { useSSE } from '../useSSE'

interface Props {
  gid: string
  onBack: () => void
}

function BackButton({ onBack }: { onBack: () => void }) {
  return (
    <button type="button" className="btn btn-ghost back" onClick={onBack}>
      <span aria-hidden="true">←</span> All jobs
    </button>
  )
}

function When({ iso, now }: { iso: string; now: number }) {
  const abs = absoluteTime(iso)
  if (!abs) return <span className="muted">—</span>
  return (
    <span>
      {abs} <span className="muted">({timeAgo(iso, now)})</span>
    </span>
  )
}

export default function JobDetail({ gid, onBack }: Props) {
  const [task, setTask] = useState<TaskRun | null>(null)
  const [events, setEvents] = useState<AuditEvent[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const now = useNow()

  const load = useCallback(() => {
    setLoading(true)
    setError(null)
    Promise.all([getTask(gid), listTaskEvents(gid)]).then(([t, e]) => {
      setTask(t)
      setEvents(e ?? [])
      setLoading(false)
    }).catch(err => {
      setError(err instanceof Error ? err.message : String(err))
      setLoading(false)
    })
  }, [gid])

  useEffect(() => { load() }, [load])

  const refreshTask = useCallback(() => {
    getTask(gid).then(setTask).catch(() => {})
  }, [gid])

  const handleSSEEvent = useCallback((event: AuditEvent) => {
    if (event.task_gid !== gid) return
    setEvents(prev => [event, ...prev])
    // refresh task state too
    getTask(gid).then(setTask).catch(() => {})
  }, [gid])

  useSSE(handleSSEEvent)

  if (loading && !task) {
    return (
      <div>
        <BackButton onBack={onBack} />
        <div className="card card-body" aria-busy="true">
          <span className="skeleton" style={{ width: '45%', height: 22, marginBottom: 12 }} />
          <span className="skeleton" style={{ width: '25%', marginBottom: 28 }} />
          <span className="skeleton" style={{ width: '100%', height: 28, marginBottom: 12 }} />
          <span className="skeleton" style={{ width: '70%' }} />
        </div>
      </div>
    )
  }

  if (!task) {
    const notFound = error?.includes('404')
    return (
      <div>
        <BackButton onBack={onBack} />
        <div className="card">
          {notFound ? (
            <EmptyState icon="?" title="Task not found">
              No run exists for <code>{gid}</code>.
            </EmptyState>
          ) : (
            <div className="card-body">
              <Notice
                tone="critical"
                title="Couldn't load this task"
                action={<button type="button" className="btn btn-sm" onClick={load}>Try again</button>}
              >
                <div className="secondary">{error ?? 'Unknown error'}</div>
              </Notice>
            </div>
          )}
        </div>
      </div>
    )
  }

  const pr = prUrl(task)
  const halted = isRetryable(task.state)

  const details: [string, ReactNode][] = [
    ['State', (
      <span style={{ display: 'inline-flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
        <StateBadge state={task.state} />
        {halted && task.failed_from_state && <span className="muted">during {task.failed_from_state}</span>}
      </span>
    )],
    ['Attempts', <span style={{ fontVariantNumeric: 'tabular-nums' }}>{task.attempt_count} / {task.max_attempts}</span>],
    ['Source', <SourceTag source={task.source} />],
    ['Repository', task.repo ? <span className="mono">{task.repo}</span> : <span className="muted">—</span>],
    ['Branch', task.branch ? <span className="mono">{task.branch}</span> : <span className="muted">—</span>],
    ['Pull request', pr ? <ExtLink href={pr}>#{task.pr_number}</ExtLink> : <span className="muted">—</span>],
    ['Head SHA', task.pr_head_sha
      ? <span className="mono" title={task.pr_head_sha}>{task.pr_head_sha.slice(0, 12)}</span>
      : <span className="muted">—</span>],
    ['Local path', task.local_repo_path
      ? <span className="mono" title={task.local_repo_path}>{task.local_repo_path}</span>
      : <span className="muted">—</span>],
    ['Asana GID', <span className="mono">{task.asana_task_gid}</span>],
    ['Created', <When iso={task.created_at} now={now} />],
    ['Updated', <When iso={task.updated_at} now={now} />],
  ]

  return (
    <div>
      <BackButton onBack={onBack} />

      <div className="detail-head">
        <div style={{ minWidth: 0, flex: '1 1 400px' }}>
          <h1 className="detail-title">{task.task_title || task.asana_task_gid}</h1>
          <div className="detail-meta">
            <StateBadge state={task.state} />
            {task.task_url && <ExtLink href={task.task_url}>Asana task</ExtLink>}
            {pr && <ExtLink href={pr}>PR #{task.pr_number}</ExtLink>}
            {task.repo && <span className="mono">{task.repo}</span>}
            <span>updated {timeAgo(task.updated_at, now)}</span>
          </div>
        </div>
        {halted && (
          <RetryButton gid={task.asana_task_gid} onDone={refreshTask} size="md" />
        )}
      </div>

      <section className="card card-body section" aria-label="Progress">
        <PhaseBar state={task.state} failedFrom={task.failed_from_state} />
      </section>

      {task.last_error && (
        <Notice tone="critical" title={task.failed_from_state ? `Last error (during ${task.failed_from_state})` : 'Last error'}>
          <pre>{task.last_error}</pre>
        </Notice>
      )}

      <div className="detail-grid">
        <section className="card">
          <div className="card-head">
            <h2 className="card-title">Audit trail</h2>
            <span className="muted" style={{ fontSize: 'var(--fs-sm)' }}>
              {events.length} event{events.length === 1 ? '' : 's'}
            </span>
          </div>
          <div className="card-body">
            <AuditTimeline events={events} />
          </div>
        </section>

        <section className="card detail-side">
          <div className="card-head">
            <h2 className="card-title">Details</h2>
          </div>
          <div className="card-body">
            <dl className="kv">
              {details.map(([k, v]) => (
                <div key={k} style={{ display: 'contents' }}>
                  <dt>{k}</dt>
                  <dd>{v}</dd>
                </div>
              ))}
            </dl>
          </div>
        </section>
      </div>
    </div>
  )
}
