import { useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import toast from 'react-hot-toast'
import { KeyRound, Loader2 } from 'lucide-react'

import { authAPI } from '../api/auth'
import { MyDevicesPanel } from '../components/MyDevicesPanel'
import { useAuthStore } from '../stores/auth'
import { ProfileEditDialog } from './ProfileEditDialog'
import { ProfileOverview } from './ProfileOverview'
import { ProfilePlaybackSettings } from './ProfilePlaybackSettings'
import { WatchHistoryPanel } from './WatchHistoryPage'

const PROFILE_TABS = [
  { value: 'history', label: '观看历史' },
  { value: 'info', label: '资料与安全' },
  { value: 'playback', label: '播放设置' },
  { value: 'devices', label: '我的设备' },
] as const

type ProfileTab = typeof PROFILE_TABS[number]['value']

export function ProfilePage() {
  const user = useAuthStore((s) => s.user)
  const location = useLocation()
  const navigate = useNavigate()
  const requestedTab = new URLSearchParams(location.search).get('tab')
  const activeTab: ProfileTab = PROFILE_TABS.find((tab) => tab.value === requestedTab)?.value ?? 'history'

  const [editingProfile, setEditingProfile] = useState(false)
  const [oldPwd, setOldPwd] = useState('')
  const [newPwd, setNewPwd] = useState('')
  const [signOutDevices, setSignOutDevices] = useState(false)
  const [savingPassword, setSavingPassword] = useState(false)

  const changeTab = (tab: ProfileTab) => {
    const params = new URLSearchParams(location.search)
    if (tab === 'history') params.delete('tab')
    else params.set('tab', tab)
    navigate({ pathname: location.pathname, search: params.toString(), hash: '' }, { preventScrollReset: true })
  }

  const onTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    let next: number
    if (event.key === 'ArrowRight') next = (index + 1) % PROFILE_TABS.length
    else if (event.key === 'ArrowLeft') next = (index + PROFILE_TABS.length - 1) % PROFILE_TABS.length
    else if (event.key === 'Home') next = 0
    else if (event.key === 'End') next = PROFILE_TABS.length - 1
    else return
    event.preventDefault()
    changeTab(PROFILE_TABS[next].value)
    document.getElementById(`profile-tab-${PROFILE_TABS[next].value}`)?.focus()
  }

  const onPwd = async (e: FormEvent) => {
    e.preventDefault()
    if (savingPassword) return
    setSavingPassword(true)
    try {
      await authAPI.changePassword(oldPwd, newPwd, signOutDevices)
      if (signOutDevices) {
        useAuthStore.getState().logout()
        toast.success('密码已更新，请使用新密码重新登录')
        navigate('/login', { replace: true })
        return
      }
      toast.success('密码已更新')
      setOldPwd('')
      setNewPwd('')
    } catch (err: unknown) {
      const msg =
        (err as { response?: { data?: { error?: string } } })?.response?.data?.error ??
        '密码更新失败'
      toast.error(msg)
    } finally {
      setSavingPassword(false)
    }
  }

  return (
    <div className="space-y-4 text-(--app-text)">
      <header>
        <h1 className="font-display text-2xl font-semibold">个人主页</h1>
      </header>
      <ProfileOverview user={user} onEdit={() => setEditingProfile(true)} />
      {editingProfile && user && <ProfileEditDialog user={user} onClose={() => setEditingProfile(false)} />}

      <div role="tablist" aria-label="个人主页分类" className="flex gap-5 overflow-x-auto border-b border-(--app-border)">
        {PROFILE_TABS.map((tab, index) => (
          <button
            key={tab.value}
            type="button"
            id={`profile-tab-${tab.value}`}
            role="tab"
            aria-selected={activeTab === tab.value}
            aria-controls={`profile-panel-${tab.value}`}
            tabIndex={activeTab === tab.value ? 0 : -1}
            onClick={() => changeTab(tab.value)}
            onKeyDown={(event) => onTabKeyDown(event, index)}
            className={`-mb-px min-h-11 shrink-0 border-b-2 py-2 text-sm font-medium transition-colors ${activeTab === tab.value ? 'border-(--app-text) text-(--app-text)' : 'border-transparent text-(--app-muted) hover:text-(--app-text)'}`}
          >
            {tab.label}
          </button>
        ))}
      </div>

      <div id="profile-panel-history" role="tabpanel" aria-labelledby="profile-tab-history" hidden={activeTab !== 'history'}>
        {activeTab === 'history' && <WatchHistoryPanel embedded />}
      </div>

      <div id="profile-panel-info" role="tabpanel" aria-labelledby="profile-tab-info" hidden={activeTab !== 'info'} className="space-y-4">
        <form onSubmit={onPwd} className="rounded-xl bg-(--app-panel) p-4 sm:p-5">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-base font-semibold">修改密码</h2>
            <span className="text-xs text-(--app-muted)">新密码至少 6 位</span>
          </div>
          <fieldset disabled={savingPassword} className="grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4">
            <Field label="当前密码">
              <input
                required
                type="password"
                className="input-base"
                value={oldPwd}
                onChange={(e) => setOldPwd(e.target.value)}
                autoComplete="current-password"
              />
            </Field>
            <Field label="新密码">
              <input
                required
                type="password"
                className="input-base"
                minLength={6}
                value={newPwd}
                onChange={(e) => setNewPwd(e.target.value)}
                autoComplete="new-password"
              />
            </Field>
            <label className="flex min-h-11 items-start gap-3 py-2 text-sm sm:col-span-2">
              <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-brand-500" checked={signOutDevices} onChange={(event) => setSignOutDevices(event.target.checked)} />
              <span>
                <span className="block font-medium">改密后同时退出所有网页</span>
                <span className="mt-1 block text-xs text-(--app-muted)">改密后播放器需重新登录。勾选后，所有网页（包括当前网页）也会退出。</span>
              </span>
            </label>
          </fieldset>
          <div className="mt-3 flex justify-end">
            <button type="submit" disabled={savingPassword} className="btn-outline">
              {savingPassword ? <Loader2 size={16} className="animate-spin" /> : <KeyRound size={16} />}
              {savingPassword ? '更新中…' : '更新密码'}
            </button>
          </div>
        </form>
      </div>

      <div id="profile-panel-playback" role="tabpanel" aria-labelledby="profile-tab-playback" hidden={activeTab !== 'playback'}>
        <ProfilePlaybackSettings active={activeTab === 'playback'} />
      </div>

      <div id="profile-panel-devices" role="tabpanel" aria-labelledby="profile-tab-devices" hidden={activeTab !== 'devices'} className="space-y-4">
        {activeTab === 'devices' && <MyDevicesPanel />}
      </div>

    </div>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block min-w-0">
      <span className="mb-1.5 block text-sm text-(--app-muted)">{label}</span>
      {children}
    </label>
  )
}
