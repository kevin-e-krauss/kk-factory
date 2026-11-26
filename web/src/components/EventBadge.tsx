const EVENT_TONES: Record<string, string> = {
  state_change: 'info',
  agent_run:    'purple',
  review:       'warning',
  test:         'teal',
  pr_opened:    'good',
  comment:      'cyan',
  error:        'critical',
  info:         'neutral',
}

export function eventTone(eventType: string): string {
  return EVENT_TONES[eventType] ?? 'neutral'
}

export function eventLabel(eventType: string): string {
  return eventType.replace(/_/g, ' ')
}

// Coloured timeline dot; the colour comes from the tone-* class on an ancestor.
export default function EventBadge({ eventType }: { eventType: string }) {
  return <span className="tl-dot" title={eventLabel(eventType)} aria-hidden="true" />
}
