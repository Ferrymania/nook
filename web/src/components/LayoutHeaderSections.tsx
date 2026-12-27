import { useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { ArrowLeft, Menu } from 'lucide-react'

import type { User } from '../types'
import { HeaderSearch } from './HeaderSearch'
import { MEDIA_NAV_ITEMS, resolveHeaderBack, isSidebarLinkActive } from './layoutNavigation'
import { LayoutThemeToggle } from './LayoutThemeToggle'
import { LayoutUserMenu } from './LayoutUserMenu'
import type { ThemeMode, useThemeMode } from './useThemeMode'

type LayoutThemeState = ReturnType<typeof useThemeMode>

type LayoutPermissionState = {
  can: (key: string) => boolean
  isAdmin: boolean
}

type LayoutHeaderProps = {
  permissions: LayoutPermissionState
  theme: LayoutThemeState
  onOpenMobileDrawer: () => void
  user: User | null | undefined
  onLogout: () => void
  showSidebar?: boolean
  hideSearch?: boolean
  pathname?: string
}

export function LayoutHeader({
  permissions,
  theme,
  onOpenMobileDrawer,
  user,
  onLogout,
  showSidebar,
  hideSearch,
  pathname = '',
}: LayoutHeaderProps) {
  const navigate = useNavigate()
  const { search, state } = useLocation()
  const [isProfileOpen, setIsProfileOpen] = useState(false)
  // 通过搜索或继续观看进入的剧集有独立的返回入口，窄屏避免显示两个返回按钮。
  const hasDetailBack = pathname.startsWith('/library/') && (state?.fromHeaderSearch || state?.fromHomeResume)
  const headerBack = hasDetailBack ? null : resolveHeaderBack(pathname, search, state?.segmentReturnTo)

  return (
    <header className="nook-header relative z-30 flex h-16 shrink-0 items-center justify-between gap-2 border-b border-(--app-border) bg-(--app-header-bg) px-3 sm:h-18 sm:gap-4 sm:px-4 md:px-8">
      {/* Left: back / menu / brand */}
      <div className="flex items-center gap-2 shrink-0 sm:gap-3">
        {headerBack ? (
          <button
            type="button"
            onClick={() => navigate(headerBack.to)}
            className="inline-flex items-center gap-1.5 rounded-xl border border-(--app-border) px-2.5 py-2 text-xs font-semibold text-(--app-subtle) transition-colors hover:bg-(--app-hover) hover:text-(--app-text) lg:hidden"
            title={headerBack.label}
          >
            <ArrowLeft size={16} />
            <span className="max-w-18 truncate sm:max-w-none">{headerBack.label}</span>
          </button>
        ) : null}
        <button
          onClick={onOpenMobileDrawer}
          className="rounded-xl border border-(--app-border) p-2.5 text-(--app-muted) hover:bg-(--app-hover) hover:text-(--app-text) transition-colors lg:hidden"
          title="打开菜单"
        >
          <Menu size={18} />
        </button>
        <Link to="/" className={`nook-brand flex items-center gap-2.5 ${showSidebar ? 'lg:hidden' : 'hidden sm:flex'}`}>
          <img
            src="/brand/logo-192.png?v=2"
            alt="Nook"
            className="h-9 w-9 rounded-lg object-contain"
          />
          <span className="hidden font-display text-lg font-black tracking-tight text-(--app-text) sm:inline-block">
            Nook
          </span>
        </Link>
      </div>

      {!showSidebar && <LayoutMediaNavigation />}

      {/* Middle: Search Box */}
      <div className="nook-header-search flex min-w-0 flex-1 max-w-xl mx-auto">
        {!hideSearch && <HeaderSearch key={user?.id} userId={user?.id} />}
      </div>

      {/* Right: Actions (Theme Toggle & User Menu) */}
      <LayoutHeaderActions
        permissions={permissions}
        themeMode={theme.mode}
        onThemeChange={theme.setMode}
        user={user}
        isProfileOpen={isProfileOpen}
        onToggleProfile={() => setIsProfileOpen((open) => !open)}
        onCloseProfile={() => setIsProfileOpen(false)}
        onLogout={onLogout}
      />
    </header>
  )
}

function LayoutMediaNavigation() {
  const location = useLocation()

  return (
    <nav className="nook-media-navigation hidden lg:flex" aria-label="影视导航">
      {MEDIA_NAV_ITEMS.slice(0, 4).map((item) => {
        const active = isSidebarLinkActive(item.to, location.pathname, location.search, item.end)
        return (
          <Link key={item.to} to={item.to} aria-current={active ? 'page' : undefined}>
            {item.label}
          </Link>
        )
      })}
    </nav>
  )
}

type LayoutHeaderActionsProps = {
  permissions: LayoutPermissionState
  themeMode: ThemeMode
  onThemeChange: (mode: ThemeMode) => void
  user: User | null | undefined
  isProfileOpen: boolean
  onToggleProfile: () => void
  onCloseProfile: () => void
  onLogout: () => void
}

function LayoutHeaderActions({
  themeMode,
  onThemeChange,
  user,
  isProfileOpen,
  onToggleProfile,
  onCloseProfile,
  onLogout,
}: LayoutHeaderActionsProps) {
  return (
    <div className="flex shrink-0 items-center gap-2 sm:gap-3 md:gap-4">
      <div className="hidden items-center gap-3 sm:flex md:gap-4">
        <LayoutThemeToggle mode={themeMode} onChange={onThemeChange} />
        <span className="h-6 w-px bg-(--app-border)" />
      </div>
      <LayoutUserMenu
        user={user}
        isOpen={isProfileOpen}
        onToggle={onToggleProfile}
        onClose={onCloseProfile}
        onLogout={onLogout}
        themeMode={themeMode}
        onThemeChange={onThemeChange}
      />
    </div>
  )
}
