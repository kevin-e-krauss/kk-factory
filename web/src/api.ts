export interface TaskRun {
  asana_task_gid: string
  task_title: string
  task_url: string
  task_updated_at: string
  state: string
  source: string // "asana" | "pr"
  attempt_count: number
  max_attempts: number
  repo: string
  branch: string
  pr_number: number
  pr_head_sha: string
  last_error: string
  failed_from_state?: string // state the run was in when it failed / paused
  local_repo_path?: string
  created_at: string
  updated_at: string
}

export interface AuditEvent {
  id: number
  task_gid: string
  event_type: string
  phase: string
  message: string
  metadata: string
  created_at: string
}

export async function listTasks(): Promise<TaskRun[]> {
  const r = await fetch('/api/tasks')
  if (!r.ok) throw new Error(`listTasks: ${r.status}`)
  return r.json()
}

export async function getTask(gid: string): Promise<TaskRun> {
  const r = await fetch(`/api/tasks/${gid}`)
  if (!r.ok) throw new Error(`getTask: ${r.status}`)
  return r.json()
}

export async function listTaskEvents(gid: string, limit = 100): Promise<AuditEvent[]> {
  const r = await fetch(`/api/tasks/${gid}/events?limit=${limit}`)
  if (!r.ok) throw new Error(`listTaskEvents: ${r.status}`)
  return r.json()
}

export async function listRecentEvents(limit = 50): Promise<AuditEvent[]> {
  const r = await fetch(`/api/events?limit=${limit}`)
  if (!r.ok) throw new Error(`listRecentEvents: ${r.status}`)
  return r.json()
}

export async function retryTask(gid: string): Promise<void> {
  const r = await fetch(`/api/tasks/${gid}/retry`, { method: 'POST' })
  if (!r.ok) {
    const text = await r.text()
    throw new Error(text || `retry failed: ${r.status}`)
  }
}

export async function bootstrapPR(prURL: string): Promise<void> {
  const r = await fetch('/api/pr-bootstrap', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ pr_url: prURL }),
  })
  if (!r.ok) {
    const text = await r.text()
    throw new Error(text || `bootstrap failed: ${r.status}`)
  }
}
