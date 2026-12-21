import type { RefreshOutcome } from '../utils/authRefresh'

// 前 5 次沿用原快速退避间隔；之后进入 60s 慢速重试并不再放弃，
// 服务重启或网络恢复后仍能自动重连（清理函数可随时取消定时器）。
const FAST_RECONNECT_ATTEMPTS = 5
const SLOW_RECONNECT_INTERVAL = 60_000

// token 过期前 30 秒即视为失效，给刷新留出余量。
const TOKEN_EXPIRY_SKEW_MS = 30_000

// decodeJwtExpiryMs 解析 JWT 的 exp 声明并换算成毫秒时间戳。
// 解析失败（非 JWT / 结构异常）返回 null，调用方据此放行重连。
function decodeJwtExpiryMs(token: string): number | null {
  const segment = token.split('.')[1]
  if (!segment) return null
  try {
    // JWT 使用 base64url 编码，需先还原字符集并补齐 padding。
    const normalized = segment.replace(/-/g, '+').replace(/_/g, '/')
    const padded = normalized.padEnd(Math.ceil(normalized.length / 4) * 4, '=')
    const claims = JSON.parse(atob(padded)) as { exp?: unknown }
    return typeof claims.exp === 'number' ? claims.exp * 1000 : null
  } catch {
    return null
  }
}

// isTokenExpired 判断 token 是否已过期或即将过期。
function isTokenExpired(token: string): boolean {
  const expiry = decodeJwtExpiryMs(token)
  if (expiry === null) return false
  return Date.now() >= expiry - TOKEN_EXPIRY_SKEW_MS
}

type Listener = {
  onEvent: (topic: string, payload: unknown) => void
  onConnected?: () => void
  onDisconnected?: () => void
}

type Refresh = () => Promise<RefreshOutcome>

// 同一标签页内按令牌共享连接，换账号或刷新令牌时隔离新旧会话的事件。
const connections = new Map<string, { listeners: Set<Listener>; close: () => void }>()

export function subscribeWebSocket(token: string, listener: Listener, refresh: Refresh) {
  let connection = connections.get(token)
  if (!connection) {
    const listeners = new Set<Listener>()
    connection = { listeners, close: connect(token, listeners, refresh) }
    connections.set(token, connection)
  }
  connection.listeners.add(listener)
  return () => {
    if (!connection.listeners.delete(listener)) return
    if (!connection.listeners.size) {
      connections.delete(token)
      connection.close()
    }
    listener.onDisconnected?.()
  }
}

function connect(token: string, listeners: Set<Listener>, refresh: Refresh) {
  function notify(deliver: (listener: Listener) => void) {
    for (const listener of listeners) {
      try {
        deliver(listener)
      } catch (error) {
        // 单个页面的处理异常不能影响其他订阅或阻止重连。
        console.error('WebSocket 事件处理失败', error)
      }
    }
  }

  let closed = false
  let socket: WebSocket | undefined
  let timer: number | undefined
  let reconnectAttempts = 0

  // 失效的 token 握手必然 401。先走刷新流程：成功会更新 token 并让本
  // effect 重建连接；「暂时不可用」（部署/重启窗口的网络故障）时保留
  // 会话继续退避重试；只有服务端明确判定凭证失效才会停止重连。
  const refreshSession = () => {
    void refresh().then(outcome => {
      if (!closed && outcome === 'transient') {
        timer = window.setTimeout(refreshSession, SLOW_RECONNECT_INTERVAL)
      }
    })
  }

  const open = () => {
    if (closed) return
    if (isTokenExpired(token)) {
      refreshSession()
      return
    }
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const url = `${proto}//${window.location.host}/api/ws?token=${encodeURIComponent(token)}`
    const ws = new WebSocket(url)
    socket = ws
    ws.onopen = () => {
      if (closed) return
      reconnectAttempts = 0
      notify(listener => listener.onConnected?.())
    }
    ws.onmessage = (ev) => {
      if (closed) return
      try {
        const msg = JSON.parse(ev.data)
        if (msg && typeof msg.topic === 'string') {
          notify(listener => listener.onEvent(msg.topic, msg.payload))
        }
      } catch {
        // ignore malformed frames
      }
    }
    ws.onclose = (event) => {
      if (closed) return
      notify(listener => listener.onDisconnected?.())
      // 服务端撤销会话或 token 过期时，交给共享的刷新流程处理。
      if (event.code === 4001 || isTokenExpired(token)) {
        refreshSession()
        return
      }
      reconnectAttempts += 1
      // 快速阶段保持原有线性退避，之后固定 60s 慢速重试；
      // timer 始终只有一个在途，cleanup 时统一清除，不会堆积。
      const delay =
        reconnectAttempts <= FAST_RECONNECT_ATTEMPTS
          ? Math.min(3_000 * reconnectAttempts, 30_000)
          : SLOW_RECONNECT_INTERVAL
      timer = window.setTimeout(open, delay)
    }
  }

  open()
  return () => {
    closed = true
    window.clearTimeout(timer)
    socket?.close()
  }
}
