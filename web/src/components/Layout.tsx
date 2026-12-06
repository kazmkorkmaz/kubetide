import { useEffect } from 'react'
import { NavLink, useNavigate } from 'react-router-dom'
import {
  Server, ArrowUpCircle, LogOut, ChevronRight, LayoutDashboard, Layers, Brain, ScrollText, Bell, Settings, Eye,
} from 'lucide-react'
import { useAuthStore } from '../stores/auth'
import { getMe } from '../api/client'

// Three ships on a rising tide — "all fleets rise together"
function TideLogo({ size = 18 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
      {/* Ship 1 — left, largest */}
      <line x1="4.5" y1="4" x2="4.5" y2="11" stroke="currentColor" strokeWidth="0.8" opacity="0.7"/>
      <line x1="1.5" y1="5" x2="7.5" y2="5" stroke="currentColor" strokeWidth="0.7" opacity="0.6"/>
      <path d="M1.5,5 Q4.5,7.5 7.5,5 L7,10 Q4.5,11 2,10 Z" fill="currentColor" opacity="0.95"/>
      <path d="M1 11 Q4.5 12.5 8 11 L7.5 12.5 L0.5 12.5 Z" fill="currentColor"/>
      {/* Ship 2 — center */}
      <line x1="12" y1="5.5" x2="12" y2="11" stroke="currentColor" strokeWidth="0.8" opacity="0.55"/>
      <line x1="9.5" y1="6.5" x2="14.5" y2="6.5" stroke="currentColor" strokeWidth="0.7" opacity="0.5"/>
      <path d="M9.5,6.5 Q12,8.5 14.5,6.5 L14,10.5 Q12,11.5 10,10.5 Z" fill="currentColor" opacity="0.72"/>
      <path d="M9 11 Q12 12.5 15 11 L14.5 12.5 L9.5 12.5 Z" fill="currentColor" opacity="0.85"/>
      {/* Ship 3 — right, smallest */}
      <line x1="19.5" y1="7" x2="19.5" y2="11" stroke="currentColor" strokeWidth="0.8" opacity="0.4"/>
      <line x1="17.5" y1="7.5" x2="21.5" y2="7.5" stroke="currentColor" strokeWidth="0.7" opacity="0.35"/>
      <path d="M17.5,7.5 Q19.5,9 21.5,7.5 L21,10.5 Q19.5,11.5 18,10.5 Z" fill="currentColor" opacity="0.5"/>
      <path d="M17 11 Q19.5 12 22 11 L21.5 12.5 L17.5 12.5 Z" fill="currentColor" opacity="0.65"/>
      {/* Rising tide lifting all ships */}
      <path d="M0.5 14 Q4 12.5 7.5 14 Q10.5 15.5 12 14 Q13.5 12.5 16.5 14 Q20 15.5 23.5 14"
        stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" fill="none"/>
    </svg>
  )
}

interface Props {
  children: React.ReactNode
}

const navItems = [
  { to: '/', icon: LayoutDashboard, label: 'Dashboard' },
  { to: '/clusters', icon: Server, label: 'Clusters' },
  { to: '/upgrades', icon: ArrowUpCircle, label: 'Upgrades' },
  { to: '/batches', icon: Layers, label: 'Batch upgrades' },
  { to: '/intelligence', icon: Brain, label: 'Intelligence' },
]

const adminItems = [
  { to: '/audit', icon: ScrollText, label: 'Audit log' },
  { to: '/notifications', icon: Bell, label: 'Notifications' },
  { to: '/settings', icon: Settings, label: 'Settings' },
]

export function Layout({ children }: Props) {
  const { username, user, token, setAuth, logout } = useAuthStore()
  const navigate = useNavigate()
  const isAdmin = (user?.role ?? 'admin') === 'admin'

  // read-only users: hide every control marked admin-only (the API refuses them anyway)
  useEffect(() => {
    document.body.classList.toggle('readonly', !isAdmin)
  }, [isAdmin])

  // sessions from before roles existed: learn the role once
  useEffect(() => {
    if (token && !user) getMe().then(u => setAuth(token, u)).catch(() => {})
  }, [token, user])

  const handleLogout = () => {
    logout()
    navigate('/login')
  }

  return (
    <div className="flex h-screen overflow-hidden">
      {/* Sidebar */}
      <aside className="w-56 flex-shrink-0 flex flex-col border-r border-[#0e2030] bg-[#07111a]">
        {/* Logo */}
        <div className="px-5 py-5 border-b border-[#0e2030]">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-cyan-600 flex items-center justify-center flex-shrink-0 shadow-lg shadow-cyan-900/40">
              <TideLogo size={18} />
            </div>
            <div>
              <p className="font-bold text-white text-sm leading-none tracking-wide">Kubetide</p>
              <p className="text-[10px] text-slate-500 mt-0.5 leading-none">All fleets rise together</p>
            </div>
          </div>
        </div>

        {/* Navigation */}
        <nav className="flex-1 px-3 py-4 space-y-1 overflow-y-auto">
          {[...navItems, ...(isAdmin ? adminItems : [])].map(({ to, icon: Icon, label }, i) => (
            <div key={to}>
            {isAdmin && i === navItems.length && <p className="px-3 pb-1 pt-4 text-[10px] uppercase tracking-wider text-slate-600">Administration</p>}
            <NavLink
              key={to}
              to={to}
              end={to === '/'}
              className={({ isActive }) =>
                `flex items-center gap-3 px-3 py-2.5 rounded-xl text-sm font-medium transition-all group ${
                  isActive
                    ? 'bg-cyan-600/15 text-cyan-400 border border-cyan-600/20'
                    : 'text-slate-400 hover:text-slate-200 hover:bg-[#0e2030]'
                }`
              }
            >
              {({ isActive }) => (
                <>
                  <Icon size={16} className={isActive ? 'text-cyan-400' : 'text-slate-500 group-hover:text-slate-400'} />
                  {label}
                  {isActive && <ChevronRight size={12} className="ml-auto text-cyan-400/60" />}
                </>
              )}
            </NavLink>
            </div>
          ))}
        </nav>

        {/* User area */}
        <div className="p-3 border-t border-[#0e2030]">
          {!isAdmin && (
            <p className="mb-2 flex items-center gap-1.5 rounded-lg border border-amber-700/30 bg-amber-900/10 px-3 py-1.5 text-[11px] text-amber-300/90"
              title="You can look at everything but not change anything">
              <Eye size={12} /> Read-only access
            </p>
          )}
          <button
            onClick={handleLogout}
            className="w-full flex items-center gap-3 px-3 py-2.5 rounded-xl text-sm text-slate-400 hover:text-red-400 hover:bg-red-900/10 transition-all group"
          >
            <div className="w-6 h-6 rounded-full bg-cyan-600/20 border border-cyan-600/30 flex items-center justify-center flex-shrink-0">
              <span className="text-[10px] font-bold text-cyan-400">{username?.[0]?.toUpperCase()}</span>
            </div>
            <span className="flex-1 text-left min-w-0">
              <span className="block truncate">{user?.name || username}</span>
              {user && <span className="block truncate text-[10px] text-slate-600">{user.role}{user.source && user.source !== 'local' ? ` · ${user.source}` : ''}</span>}
            </span>
            <LogOut size={14} className="flex-shrink-0 opacity-0 group-hover:opacity-100 transition-opacity" />
          </button>
        </div>
      </aside>

      {/* Main */}
      <main className="flex-1 overflow-y-auto bg-[#060d14]">
        {children}
      </main>
    </div>
  )
}

export function PageHeader({ title, subtitle, actions }: { title: string; subtitle?: string; actions?: React.ReactNode }) {
  return (
    <div className="px-8 py-6 border-b border-[#1f2937]">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold text-white">{title}</h1>
          {subtitle && <p className="text-sm text-slate-500 mt-0.5">{subtitle}</p>}
        </div>
        {actions && <div className="flex items-center gap-3">{actions}</div>}
      </div>
    </div>
  )
}
