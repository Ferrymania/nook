import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import {
  FolderLock,
  Info,
  KeyRound,
  Loader2,
  MonitorSmartphone,
  Pencil,
  ShieldCheck,
  Trash2,
  UserCheck,
  UserX,
  X,
} from 'lucide-react'

import type { AdminUser, User } from '../types'

type AdminUsersTableProps = {
  users: AdminUser[]
  editingID: string | null
  editingUsername: string
  resettingPasswordID: string | null
  onEditingUsernameChange: (value: string) => void
  onSaveEdit: (id: string) => void
  onCancelEdit: () => void
  onStartEdit: (user: User) => void
  onResetPassword: (user: User) => void
  onConfigureLibraries: (user: User) => void
  onManageDevices: (user: User) => void
  onToggleStatus: (user: User) => void
  onDeleteUser: (user: User) => void
}

export function AdminUsersTable({
  users,
  editingID,
  editingUsername,
  resettingPasswordID,
  onEditingUsernameChange,
  onSaveEdit,
  onCancelEdit,
  onStartEdit,
  onResetPassword,
  onConfigureLibraries,
  onManageDevices,
  onToggleStatus,
  onDeleteUser,
}: AdminUsersTableProps) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const deadlines = users.flatMap((user) => [
      Date.parse(user.expired_at ?? ''),
      Date.parse(user.login_locked_until ?? ''),
    ])
    let timer: number | undefined
    function updateStatusTime() {
      const current = Date.now()
      setNow(current)
      const next = Math.min(...deadlines.filter((deadline) => deadline > current))
      if (Number.isFinite(next)) {
        timer = window.setTimeout(updateStatusTime, Math.min(next - current, 2_147_483_647))
      }
    }
    updateStatusTime()
    return () => window.clearTimeout(timer)
  }, [users])

  return (
    <div className="glass-panel table-scroll">
      <table className="min-w-[760px] w-full text-left text-sm">
        <thead className="text-xs text-sand-500">
          <tr>
            <th className="py-2 whitespace-nowrap">用户名</th>
            <th className="whitespace-nowrap">
              <div className="flex items-center gap-1">角色<AdminRoleInfo /></div>
            </th>
            <th className="whitespace-nowrap">媒体库</th>
            <th className="whitespace-nowrap">状态</th>
            <th className="whitespace-nowrap">最近登录</th>
            <th className="whitespace-nowrap text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          {users.map((u) => (
            <tr key={u.id} id={`admin-user-${u.id}`} className="border-t border-gray-200">
              <td className="py-2 text-ink-600">
                {editingID === u.id ? (
                  <input
                    className="input-base h-9 max-w-48"
                    value={editingUsername}
                    onChange={(e) => onEditingUsernameChange(e.target.value)}
                  />
                ) : (
                  <span className="inline-flex items-center gap-2">
                    {u.username}
                    {u.is_default_admin && <ShieldCheck size={15} className="text-brand-500" />}
                  </span>
                )}
              </td>
              <td className="text-ink-100 whitespace-nowrap">{u.role === 'admin' ? '管理员' : '普通用户'}</td>
              <td className="whitespace-nowrap">
                {u.role === 'admin' ? (
                  <span className="inline-flex items-center rounded-full bg-sand-100 px-2.5 py-0.5 text-xs text-sand-600 font-medium">
                    全部
                  </span>
                ) : !u.allowed_library_ids || u.allowed_library_ids.length === 0 ? (
                  <span className="inline-flex items-center rounded-full bg-green-50 border border-green-200/80 px-2.5 py-0.5 text-xs font-medium text-green-700">
                    全部
                  </span>
                ) : (
                  <button
                    type="button"
                    onClick={() => onConfigureLibraries(u)}
                    className="inline-flex items-center gap-1 rounded-full bg-brand-50 border border-brand-300 px-2.5 py-0.5 text-xs font-semibold text-brand-700 hover:bg-brand-100/70 transition-colors"
                    title="点击修改媒体库访问权限"
                  >
                    <FolderLock size={12} />
                    <span>指定 {u.allowed_library_ids.length} 个</span>
                  </button>
                )}
              </td>
              <AdminUserStatus user={u} now={now} />
              <td className="text-ink-50 whitespace-nowrap">
                <span className="inline-flex flex-wrap items-center gap-2">
                  <span>{u.last_login_at ? new Date(u.last_login_at).toLocaleString() : '从未登录'}</span>
                  {u.realtime_online && <span className="rounded-sm border border-green-400/40 px-1.5 py-0.5 text-[11px] text-green-500">在线</span>}
                </span>
              </td>
              <td className="space-x-2 py-2 text-right">
                {editingID === u.id ? (
                  <>
                    <button
                      className="rounded-lg border border-primary-400/40 px-2 py-1 text-xs text-brand-500 hover:bg-primary-400/10"
                      onClick={() => onSaveEdit(u.id)}
                    >
                      保存
                    </button>
                    <button
                      className="rounded-lg border border-gray-300 px-2 py-1 text-xs text-ink-100 hover:bg-gray-100"
                      onClick={onCancelEdit}
                    >
                      <X size={12} />
                    </button>
                  </>
                ) : (
                  <button
                    className="rounded-lg border border-primary-400/40 px-2 py-1 text-xs text-brand-500 hover:bg-primary-400/10"
                    title="重命名用户"
                    onClick={() => onStartEdit(u)}
                  >
                    <Pencil size={12} />
                  </button>
                )}
                <button
                  className="rounded-lg border border-brand-400/40 px-2 py-1 text-xs text-brand-600 hover:bg-brand-400/10"
                  title="用户权限"
                  aria-label="用户权限"
                  onClick={() => onConfigureLibraries(u)}
                >
                  <FolderLock size={12} />
                </button>
                <button
                  className="rounded-lg border border-amber-400/40 px-2 py-1 text-xs text-amber-500 hover:bg-amber-400/10"
                  title="重置密码"
                  disabled={resettingPasswordID === u.id}
                  onClick={() => onResetPassword(u)}
                >
                  {resettingPasswordID === u.id ? <Loader2 size={12} className="animate-spin" /> : <KeyRound size={12} />}
                </button>
                <button
                  className="rounded-lg border border-sky-400/40 px-2 py-1 text-xs text-sky-500 hover:bg-sky-400/10"
                  title="登录设备管理"
                  onClick={() => onManageDevices(u)}
                >
                  <MonitorSmartphone size={12} />
                </button>
                <button
                  className={
                    'rounded-lg border px-2 py-1 text-xs disabled:cursor-not-allowed disabled:opacity-40 ' +
                    (u.is_active
                      ? 'border-orange-400/40 text-orange-500 hover:bg-orange-400/10'
                      : 'border-green-400/40 text-green-500 hover:bg-green-400/10')
                  }
                  disabled={u.is_protected && u.is_active}
                  title={u.is_active ? '禁用用户' : '解禁用户'}
                  onClick={() => onToggleStatus(u)}
                >
                  {u.is_active ? <UserX size={12} /> : <UserCheck size={12} />}
                </button>
                <button
                  className="rounded-lg border border-red-400/40 px-2 py-1 text-xs text-red-400 hover:bg-red-400/10 disabled:cursor-not-allowed disabled:opacity-40"
                  disabled={u.is_protected}
                  title={u.is_protected ? '默认管理员禁止删除' : '删除用户'}
                  onClick={() => onDeleteUser(u)}
                >
                  <Trash2 size={12} />
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function AdminUserStatus({ user, now }: { user: AdminUser; now: number }) {
  if (!user.is_active) {
    return <td className="whitespace-nowrap text-red-400">已禁用</td>
  }
  if (user.expired_at && Date.parse(user.expired_at) <= now) {
    return <td className="whitespace-nowrap text-red-400">已到期</td>
  }
  if (user.login_locked_until && Date.parse(user.login_locked_until) > now) {
    const unlockTime = new Date(user.login_locked_until).toLocaleString()
    return (
      <td className="whitespace-nowrap text-orange-600 [[data-theme=dark]_&]:text-orange-400">
        <time dateTime={user.login_locked_until} title={`解锁时间 ${unlockTime}`}>登录锁定</time>
      </td>
    )
  }
  return <td className="whitespace-nowrap text-green-500">正常</td>
}

function AdminRoleInfo() {
  const [open, setOpen] = useState(false)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const noteRef = useRef<HTMLDivElement>(null)
  const noteID = useId()

  useLayoutEffect(() => {
    const trigger = triggerRef.current
    const note = noteRef.current
    if (!open || !trigger || !note) return

    const triggerRect = trigger.getBoundingClientRect()
    const noteRect = note.getBoundingClientRect()
    const maxLeft = window.innerWidth - noteRect.width - 8
    const maxTop = window.innerHeight - noteRect.height - 8
    const below = triggerRect.bottom + 6
    const top = below <= maxTop ? below : triggerRect.top - noteRect.height - 6
    note.style.left = `${Math.max(8, Math.min(triggerRect.left, maxLeft))}px`
    note.style.top = `${Math.max(8, Math.min(top, maxTop))}px`

    const close = () => setOpen(false)
    const closeOutside = (event: PointerEvent) => {
      const target = event.target as Node
      if (!trigger.contains(target) && !note.contains(target)) close()
    }
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') close()
    }
    document.addEventListener('pointerdown', closeOutside)
    document.addEventListener('keydown', closeOnEscape)
    window.addEventListener('scroll', close, true)
    window.addEventListener('resize', close)
    return () => {
      document.removeEventListener('pointerdown', closeOutside)
      document.removeEventListener('keydown', closeOnEscape)
      window.removeEventListener('scroll', close, true)
      window.removeEventListener('resize', close)
    }
  }, [open])

  return <>
    <button ref={triggerRef} type="button" aria-label="角色权限说明" aria-expanded={open}
      aria-controls={open ? noteID : undefined} aria-describedby={open ? noteID : undefined}
      className="inline-flex size-7 items-center justify-center rounded-md text-(--app-muted) hover:bg-(--app-hover) hover:text-(--app-text) aria-expanded:text-(--app-text)"
      onClick={() => setOpen((value) => !value)}>
      <Info size={14} aria-hidden="true" />
    </button>
    {open && createPortal(
      <div ref={noteRef} id={noteID} role="note"
        className="fixed z-50 w-72 max-w-[calc(100vw-1rem)] space-y-1.5 rounded-xl border border-(--app-border) bg-(--app-panel-elevated) px-3 py-2.5 text-sm leading-6 text-(--app-muted) shadow-lg">
        <p><strong className="font-medium text-(--app-text)">管理员：</strong>全部管理权限。</p>
        <p><strong className="font-medium text-(--app-text)">普通用户：</strong>可浏览、播放和使用外部播放器，不能下载或操作文件。</p>
      </div>, document.body,
    )}
  </>
}
