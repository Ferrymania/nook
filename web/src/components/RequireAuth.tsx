import { Fragment, type ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router-dom'

import { useAuthStore } from '../stores/auth'
import { libraryAccessScope } from '../utils/libraryCacheState'

// Route guard: redirects to /login when no token is present.
export function RequireAuth({ children }: { children: ReactNode }) {
  const token = useAuthStore((s) => s.token)
  const mustChangePassword = useAuthStore((s) => s.user?.force_password_reset)
  const location = useLocation()
  const scope = useAuthStore(libraryAccessScope)

  if (!token) {
    return <Navigate to="/login" replace state={{ from: location }} />
  }
  if (mustChangePassword && location.pathname !== '/change-password') {
    return <Navigate to="/change-password" replace />
  }
  // 跨标签页换号时路由可能不变，重建页面以丢弃旧账号的本地状态。
  return <Fragment key={scope}>{children}</Fragment>
}

// Route guard: only allows users with role === "admin".
export function RequireAdmin({ children }: { children: ReactNode }) {
  const user = useAuthStore((s) => s.user)
  if (user?.role !== 'admin') {
    return <Navigate to="/" replace />
  }
  return <>{children}</>
}
