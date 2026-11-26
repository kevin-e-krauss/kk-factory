import { useEffect, useState } from 'react'
import { AuditEvent } from './api'

// Subscribes to /api/stream. Returns whether the stream is currently connected.
export function useSSE(onEvent: (event: AuditEvent) => void): boolean {
  const [connected, setConnected] = useState(false)

  useEffect(() => {
    let es: EventSource
    let retryTimeout: ReturnType<typeof setTimeout>

    function connect() {
      es = new EventSource('/api/stream')

      es.onopen = () => setConnected(true)

      es.onmessage = (e) => {
        try {
          const event: AuditEvent = JSON.parse(e.data)
          onEvent(event)
        } catch {
          // ignore malformed messages
        }
      }

      es.onerror = () => {
        setConnected(false)
        es.close()
        retryTimeout = setTimeout(connect, 3000)
      }
    }

    connect()

    return () => {
      es?.close()
      clearTimeout(retryTimeout)
    }
  // onEvent is intentionally excluded — callers should wrap in useCallback
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  return connected
}
