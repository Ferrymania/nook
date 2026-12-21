import { useEffect, useRef } from 'react'

import { useAuthStore } from '../stores/auth'
import { subscribeWebSocket } from './sharedWebSocket'

export function useWebSocket(
  onEvent: (topic: string, payload: unknown) => void,
  onConnected?: () => void,
  onDisconnected?: () => void,
) {
  const token = useAuthStore((s) => s.token)
  const onEventRef = useRef(onEvent)
  const onConnectedRef = useRef(onConnected)

  useEffect(() => { onConnectedRef.current = onConnected }, [onConnected])

  useEffect(() => {
    onEventRef.current = onEvent
  }, [onEvent])

  useEffect(() => {
    if (!token) return
    return subscribeWebSocket(token, {
      onEvent: (topic, payload) => onEventRef.current(topic, payload),
      onConnected: () => onConnectedRef.current?.(),
      onDisconnected,
    }, useAuthStore.getState().refreshSession)
  }, [token, onDisconnected])
}
