import { isWorking } from '../format'

interface Props {
  state: string
  failedFrom?: string
}

export const PHASES = ['discovered', 'inspecting', 'implementing', 'reviewing', 'publishing', 'monitoring', 'done']

export default function PhaseBar({ state, failedFrom }: Props) {
  const halted = state === 'failed' || state === 'paused'
  // When halted, place the marker on the phase the run stopped in (if known).
  const position = halted ? (failedFrom ?? '') : state
  const currentIdx = PHASES.indexOf(position)
  const haltTone = state === 'failed' ? 'critical' : 'warning'

  let caption: string | null = null
  if (halted) {
    caption = failedFrom
      ? `${state === 'failed' ? 'Failed' : 'Paused'} during ${failedFrom}`
      : `${state === 'failed' ? 'Failed' : 'Paused'} (phase unknown)`
  }

  return (
    <div>
      <ol className="phases" aria-label="Run progress">
        {PHASES.map((phase, i) => {
          const isCurrent = i === currentIdx
          const isDone = currentIdx > i || (state === 'done' && phase === 'done')
          let cls = 'phase'
          let tone = 'info'
          if (isCurrent && halted) tone = haltTone
          else if (isCurrent && phase === 'done') tone = 'good'

          if (state === 'done' && phase === 'done') cls += ' done'
          else if (isCurrent) cls += ` current tone-${tone}${!halted && isWorking(phase) ? ' is-active' : ''}`
          else if (isDone) cls += ' done'

          let node: string = String(i + 1)
          if (cls.includes(' done')) node = '✓'
          else if (isCurrent && state === 'failed') node = '✕'
          else if (isCurrent && state === 'paused') node = '❚❚'
          else if (isCurrent && !halted && isWorking(phase)) node = ''

          return (
            <li key={phase} className={cls} aria-current={isCurrent ? 'step' : undefined}>
              <span className="phase-node" style={node === '❚❚' ? { fontSize: 8 } : undefined}>{node}</span>
              <span className="phase-label">{phase}</span>
            </li>
          )
        })}
      </ol>
      {caption && (
        <div className="phase-caption">
          <span className={`badge tone-${haltTone}`}>
            <span className="badge-dot" aria-hidden="true" />
            {caption}
          </span>
        </div>
      )}
    </div>
  )
}
