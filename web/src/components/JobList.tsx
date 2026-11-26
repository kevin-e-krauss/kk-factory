import { useState } from 'react'
import { TaskRun, bootstrapPR, retryTask } from '../api'
import { ACTIVE_STATES, isRetryable, prUrl, useNow } from '../format'
import { EmptyState, ExtLink, Notice, RelTime, SourceTag, StateBadge } from './ui'

interface Props {
  tasks: TaskRun[]
  loading: boolean
  error: string | null
  onSelect: (gid: string) => void
  onRefresh: () => void
}

type Filter = 'all' | 'active' | 'attention' | 'done'

const FILTERS: { id: Filter; label: string; match: (t: TaskRun) => boolean }[] = [
  { id: 'all', label: 'All', match: () => true },
  { id: 'active', label: 'Active', match: t => ACTIVE_STATES.includes(t.state) },
  { id: 'attention', label: 'Needs attention', match: t => isRetryable(t.state) },
  { id: 'done', label: 'Done', match: t => t.state === 'done' },
]

export function RetryButton({ gid, onDone, size = 'sm' }: { gid: string; onDone: () => void; size?: 'sm' | 'md' }) {
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function handleClick(e: React.MouseEvent) {
    e.stopPropagation()
    setLoading(true)
    setError(null)
    try {
      await retryTask(gid)
      onDone()
    } catch (err) {
      // task list will reflect actual state on refresh; surface the reason in a tooltip
      setError(err instanceof Error ? err.message : 'Retry failed')
    } finally {
      setLoading(false)
    }
  }
  return (
    <button
      type="button"
      className={`btn btn-warning${size === 'sm' ? ' btn-sm' : ''}`}
      onClick={handleClick}
      onKeyDown={e => e.stopPropagation()}
      disabled={loading}
      title={error ?? 'Retry this task'}
    >
      <span aria-hidden="true">↻</span>
      {loading ? 'Retrying…' : error ? 'Retry failed' : 'Retry'}
    </button>
  )
}

function PRBootstrapForm({ onSuccess }: { onSuccess: () => void }) {
  const [value, setValue] = useState('')
  const [status, setStatus] = useState<{ ok: boolean; msg: string } | null>(null)
  const [loading, setLoading] = useState(false)

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!value.includes('github.com')) { setStatus({ ok: false, msg: 'Paste a GitHub PR URL' }); return }
    setLoading(true)
    setStatus(null)
    try {
      await bootstrapPR(value.trim())
      setStatus({ ok: true, msg: 'PR queued' })
      setValue('')
      onSuccess()
    } catch (err: any) {
      setStatus({ ok: false, msg: err.message ?? 'Failed' })
    } finally {
      setLoading(false)
    }
  }

  return (
    <form className="bootstrap" onSubmit={handleSubmit}>
      <label htmlFor="pr-url" className="sr-only">GitHub pull request URL</label>
      <input
        id="pr-url"
        className="input"
        type="url"
        placeholder="https://github.com/owner/repo/pull/123"
        value={value}
        onChange={e => { setValue(e.target.value); if (status) setStatus(null) }}
        aria-invalid={status && !status.ok ? true : undefined}
        aria-describedby={status ? 'pr-url-msg' : undefined}
      />
      <button type="submit" className="btn btn-primary" disabled={loading}>
        {loading ? 'Starting…' : 'Start from PR'}
      </button>
      {status && (
        <span id="pr-url-msg" className={`form-msg ${status.ok ? 'ok' : 'err'}`} role="status">
          <span aria-hidden="true">{status.ok ? '✓' : '!'}</span>
          {status.msg}
        </span>
      )}
    </form>
  )
}

function SkeletonRows() {
  return (
    <>
      {[0, 1, 2, 3].map(i => (
        <tr key={i} aria-hidden="true">
          <td><span className="skeleton" style={{ width: `${60 - i * 8}%`, marginBottom: 6 }} /><span className="skeleton" style={{ width: '30%', height: 10 }} /></td>
          <td><span className="skeleton" style={{ width: 90, height: 20, borderRadius: 999 }} /></td>
          <td className="hide-sm"><span className="skeleton" style={{ width: 28 }} /></td>
          <td><span className="skeleton" style={{ width: 70 }} /></td>
          <td><span className="skeleton" style={{ width: 54 }} /></td>
          <td />
        </tr>
      ))}
    </>
  )
}

export default function JobList({ tasks, loading, error, onSelect, onRefresh }: Props) {
  const [filter, setFilter] = useState<Filter>('all')
  const now = useNow()

  const active = FILTERS.find(f => f.id === filter)!
  const visible = tasks.filter(active.match)
  const showSkeleton = loading && tasks.length === 0

  return (
    <div className="card">
      <div className="card-head">
        <PRBootstrapForm onSuccess={onRefresh} />
        <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
          <button type="button" className="btn" onClick={onRefresh} title="Reload the task list">
            <span aria-hidden="true">↻</span> Refresh
          </button>
        </div>
      </div>

      <div className="card-head" style={{ paddingTop: 8, paddingBottom: 8 }}>
        <div className="segmented" role="group" aria-label="Filter tasks">
          {FILTERS.map(f => (
            <button
              key={f.id}
              type="button"
              aria-pressed={filter === f.id}
              onClick={() => setFilter(f.id)}
            >
              {f.label}
              <span className="count">{tasks.filter(f.match).length}</span>
            </button>
          ))}
        </div>
        <span className="muted" style={{ fontSize: 'var(--fs-sm)' }}>
          {visible.length} of {tasks.length} task{tasks.length === 1 ? '' : 's'}
        </span>
      </div>

      {error && (
        <div style={{ padding: '16px 16px 0' }}>
          <Notice
            tone="critical"
            title="Couldn't load tasks"
            action={<button type="button" className="btn btn-sm" onClick={onRefresh}>Try again</button>}
          >
            <div className="secondary">{error}</div>
          </Notice>
        </div>
      )}

      {!showSkeleton && tasks.length === 0 && !error ? (
        <EmptyState icon="◎" title="No tasks yet">
          Add the <code>ai-ready</code> tag to an Asana task, or start from a PR above.
        </EmptyState>
      ) : !showSkeleton && visible.length === 0 && tasks.length > 0 ? (
        <EmptyState icon="∅" title="Nothing matches this filter">
          <button type="button" className="btn btn-sm" style={{ marginTop: 8 }} onClick={() => setFilter('all')}>
            Show all tasks
          </button>
        </EmptyState>
      ) : (showSkeleton || visible.length > 0) && (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Task</th>
                <th scope="col">State</th>
                <th scope="col" className="hide-sm">Attempts</th>
                <th scope="col">Links</th>
                <th scope="col">Updated</th>
                <th scope="col"><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {showSkeleton ? <SkeletonRows /> : visible.map(t => {
                const pr = prUrl(t)
                const halted = isRetryable(t.state)
                return (
                  <tr
                    key={t.asana_task_gid}
                    className="row"
                    tabIndex={0}
                    onClick={() => onSelect(t.asana_task_gid)}
                    onKeyDown={e => {
                      if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelect(t.asana_task_gid) }
                    }}
                    aria-label={`Open ${t.task_title || t.asana_task_gid}`}
                  >
                    <td className="task-cell">
                      <div className="task-title">
                        <span className="title" title={t.task_title}>{t.task_title || t.asana_task_gid}</span>
                        <SourceTag source={t.source} />
                      </div>
                      {(t.repo || t.branch) && (
                        <div className="task-sub">
                          {t.repo && <span className="nowrap">{t.repo}</span>}
                          {t.repo && t.branch && <span aria-hidden="true" className="hide-md">·</span>}
                          {t.branch && <span className="mono hide-md" title={t.branch}>{t.branch}</span>}
                        </div>
                      )}
                      {t.last_error && (
                        <div className="task-error" title={t.last_error}>{t.last_error}</div>
                      )}
                    </td>
                    <td className="state-cell">
                      <StateBadge state={t.state} />
                      {halted && t.failed_from_state && (
                        <div className="state-note">during {t.failed_from_state}</div>
                      )}
                    </td>
                    <td className="num hide-sm">{t.attempt_count}/{t.max_attempts}</td>
                    <td>
                      <span className="links">
                        {pr && <ExtLink href={pr} label={`Pull request #${t.pr_number}`}>#{t.pr_number}</ExtLink>}
                        {t.task_url && <ExtLink href={t.task_url} label="Asana task">Asana</ExtLink>}
                        {!pr && !t.task_url && <span className="muted">—</span>}
                      </span>
                    </td>
                    <td className="muted" style={{ fontSize: 'var(--fs-sm)' }}>
                      <RelTime iso={t.updated_at} now={now} />
                    </td>
                    <td className="right">
                      <div className="actions">
                        {halted && <RetryButton gid={t.asana_task_gid} onDone={onRefresh} />}
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
