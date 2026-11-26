import { useState, useEffect, useCallback } from 'react'
import { TaskRun, AuditEvent, listTasks } from './api'
import { useSSE } from './useSSE'
import { THEMES, ThemePref, useTheme } from './theme'
import { ACTIVE_STATES } from './format'
import JobList from './components/JobList'
import JobDetail from './components/JobDetail'

function ThemePicker() {
  const { pref, setPref } = useTheme()
  return (
    <label className="theme-picker">
      <span className="label" style={{ fontSize: 'var(--fs-sm)' }}>Theme</span>
      <select
        className="select"
        value={pref}
        onChange={e => setPref(e.target.value as ThemePref)}
        aria-label="Color theme"
      >
        {THEMES.map(t => <option key={t.id} value={t.id}>{t.label}</option>)}
      </select>
    </label>
  )
}

function Stat({ label, value, color, hint }: { label: string; value: number | string; color: string; hint?: string }) {
  return (
    <div className="card stat" style={{ ['--stat-color' as string]: color }}>
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      {hint && <div className="stat-hint">{hint}</div>}
    </div>
  )
}

export default function App() {
  const [tasks, setTasks] = useState<TaskRun[]>([])
  const [selectedGID, setSelectedGID] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [lastUpdated, setLastUpdated] = useState<Date>(new Date())

  const refresh = useCallback(() => {
    listTasks().then(t => {
      setTasks(t ?? [])
      setLastUpdated(new Date())
      setError(null)
      setLoading(false)
    }).catch(err => {
      setError(err instanceof Error ? err.message : String(err))
      setLoading(false)
    })
  }, [])

  useEffect(() => { refresh() }, [refresh])
  useEffect(() => { window.scrollTo(0, 0) }, [selectedGID])

  const handleSSEEvent = useCallback((event: AuditEvent) => {
    // refresh task list whenever any event arrives
    listTasks().then(t => { setTasks(t ?? []); setLastUpdated(new Date()); setError(null) }).catch(() => {})
    void event
  }, [])

  const connected = useSSE(handleSSEEvent)

  const active = tasks.filter(t => ACTIVE_STATES.includes(t.state)).length
  const monitoring = tasks.filter(t => t.state === 'monitoring').length
  const done = tasks.filter(t => t.state === 'done').length
  const failed = tasks.filter(t => t.state === 'failed').length
  const paused = tasks.filter(t => t.state === 'paused').length

  return (
    <div className="app">
      <header className="topbar">
        <div className="topbar-inner">
          <button
            type="button"
            className="brand"
            onClick={() => setSelectedGID(null)}
            style={{ background: 'none', border: 0, padding: 0, cursor: 'pointer', font: 'inherit', fontWeight: 700 }}
            title="Back to all jobs"
          >
            <span className="brand-mark" aria-hidden="true">kk</span>
            kk-factory
          </button>
          <div className="topbar-meta">
            <span className={`live ${connected ? 'on' : 'off'}`} title={connected ? 'Receiving live updates' : 'Live stream disconnected; reconnecting'}>
              <span className="live-dot" aria-hidden="true" />
              {connected ? 'Live' : 'Reconnecting'}
            </span>
            <span className="updated" title={lastUpdated.toLocaleString()}>
              Updated {lastUpdated.toLocaleTimeString()}
            </span>
            <ThemePicker />
          </div>
        </div>
      </header>

      <main className="container">
        {selectedGID ? (
          <JobDetail gid={selectedGID} onBack={() => setSelectedGID(null)} />
        ) : (
          <>
            <div className="page-head">
              <div>
                <h1 className="page-title">Jobs</h1>
                <div className="page-sub">Asana tasks and PRs handled by the coding agent</div>
              </div>
            </div>

            <div className="stats">
              <Stat label="Total" value={loading ? '–' : tasks.length} color="var(--neutral)" />
              <Stat label="Active" value={loading ? '–' : active} color="var(--info)" hint={monitoring ? `${monitoring} monitoring` : undefined} />
              <Stat label="Done" value={loading ? '–' : done} color="var(--good)" />
              <Stat label="Failed" value={loading ? '–' : failed} color="var(--critical)" />
              <Stat label="Paused" value={loading ? '–' : paused} color="var(--warning)" />
            </div>

            <JobList
              tasks={tasks}
              loading={loading}
              error={error}
              onSelect={setSelectedGID}
              onRefresh={refresh}
            />
          </>
        )}
      </main>
    </div>
  )
}
