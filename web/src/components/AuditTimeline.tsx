import { ReactNode } from 'react'
import { AuditEvent } from '../api'
import { useNow } from '../format'
import EventBadge, { eventLabel, eventTone } from './EventBadge'
import { EmptyState, RelTime } from './ui'

interface Props {
  events: AuditEvent[]
}

// Minimal JSON syntax highlighting for pretty-printed output.
function highlight(json: string): ReactNode[] {
  const out: ReactNode[] = []
  const re = /("(?:\\.|[^"\\])*")(\s*:)?|\b(true|false|null)\b|(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/g
  let last = 0
  let m: RegExpExecArray | null
  let k = 0
  while ((m = re.exec(json))) {
    if (m.index > last) out.push(json.slice(last, m.index))
    if (m[1]) {
      out.push(<span key={k++} className={m[2] ? 'j-key' : 'j-str'}>{m[1]}</span>)
      if (m[2]) out.push(m[2])
    } else if (m[3]) {
      out.push(<span key={k++} className="j-lit">{m[3]}</span>)
    } else {
      out.push(<span key={k++} className="j-num">{m[4]}</span>)
    }
    last = re.lastIndex
  }
  if (last < json.length) out.push(json.slice(last))
  return out
}

function Metadata({ raw }: { raw: string }) {
  if (!raw || raw === '{}' || raw === 'null') return null

  let parsed: unknown
  let pretty: string
  let isJSON = true
  try {
    parsed = JSON.parse(raw)
    pretty = JSON.stringify(parsed, null, 2)
  } catch {
    isJSON = false
    pretty = raw
  }

  const keys = isJSON && parsed && typeof parsed === 'object' && !Array.isArray(parsed)
    ? Object.keys(parsed as Record<string, unknown>)
    : []
  if (isJSON && keys.length === 0 && !Array.isArray(parsed) && typeof parsed === 'object') return null

  const preview = keys.slice(0, 4).join(', ') + (keys.length > 4 ? `, +${keys.length - 4}` : '')

  return (
    <details className="meta">
      <summary>
        details
        {preview && <span className="meta-keys">{preview}</span>}
      </summary>
      <pre className="code-block">{isJSON ? highlight(pretty) : pretty}</pre>
    </details>
  )
}

export default function AuditTimeline({ events }: Props) {
  const now = useNow(15_000)

  if (events.length === 0) {
    return (
      <EmptyState icon="◷" title="No events yet">
        Events will appear here as the run progresses.
      </EmptyState>
    )
  }

  return (
    <ol className="timeline">
      {events.map(e => (
        <li key={e.id} className={`tl-item tone-${eventTone(e.event_type)}`}>
          <EventBadge eventType={e.event_type} />
          <div style={{ minWidth: 0 }}>
            <div className="tl-head">
              <span className="tl-type">{eventLabel(e.event_type)}</span>
              {e.phase && <span className="tag">{e.phase}</span>}
              <span className="tl-time"><RelTime iso={e.created_at} now={now} /></span>
            </div>
            <div className="tl-message">{e.message}</div>
            <Metadata raw={e.metadata} />
          </div>
        </li>
      ))}
    </ol>
  )
}
