import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { getAuthProviders, getMe, login, oidcLoginURL } from '../api/client'
import type { AuthProviders } from '../api/types'
import { useAuthStore } from '../stores/auth'
import { AlertCircle, ArrowRight, Layers, Zap, Eye, KeyRound } from 'lucide-react'

// Seamless wave path repeated 3× for infinite scroll
const WAVE = 'M0,12 C30,4 60,20 90,12 C120,4 150,20 180,12 C210,4 240,20 270,12 C300,4 330,20 360,12 C390,4 420,20 450,12 C480,4 510,20 540,12 C570,4 600,20 630,12 C660,4 690,20 720,12 L720,60 L0,60 Z'

function TideScene() {
  return (
    <div className="relative w-full" style={{ height: 220 }}>
      <svg viewBox="0 0 360 220" className="w-full h-full" fill="none" xmlns="http://www.w3.org/2000/svg">
        {/* Stars */}
        {[
          [30,18],[80,10],[140,22],[200,8],[260,16],[320,12],
          [55,35],[175,28],[290,38],[340,25],[110,40],[230,32],
        ].map(([x,y], i) => (
          <circle key={i} cx={x} cy={y} r="1.2" fill="#67e8f9"
            style={{ animation: `star-pulse ${1.5 + (i%4)*0.4}s ${i*0.3}s ease-in-out infinite`, opacity: 0.4 }} />
        ))}

        {/* Ship A — left, lowest & dimmest (early tide) */}
        <g className="ship-a" style={{ transformOrigin: '72px 168px' }}>
          <line x1="72" y1="102" x2="72" y2="168" stroke="#67e8f9" strokeWidth="1.2" opacity="0.35"/>
          <line x1="52" y1="106" x2="92" y2="106" stroke="#67e8f9" strokeWidth="1.0" opacity="0.3"/>
          <path d="M52,106 Q72,122 92,106 L88,158 Q72,167 56,158 Z" fill="#22d3ee" opacity="0.32"/>
          <polygon points="72,168 52,168 46,180 98,180" fill="#0e7490" opacity="0.4"/>
        </g>

        {/* Ship B — center, mid-rise & mid-opacity */}
        <g className="ship-b" style={{ transformOrigin: '180px 155px' }}>
          <line x1="180" y1="92" x2="180" y2="155" stroke="#67e8f9" strokeWidth="1.3" opacity="0.55"/>
          <line x1="158" y1="96" x2="202" y2="96" stroke="#67e8f9" strokeWidth="1.1" opacity="0.5"/>
          <path d="M158,96 Q180,113 202,96 L198,146 Q180,154 162,146 Z" fill="#22d3ee" opacity="0.62"/>
          <polygon points="180,155 158,155 152,167 208,167" fill="#0e7490" opacity="0.75"/>
        </g>

        {/* Ship C — right, highest & brightest (peak tide) */}
        <g className="ship-c" style={{ transformOrigin: '292px 142px' }}>
          <line x1="292" y1="78" x2="292" y2="142" stroke="#67e8f9" strokeWidth="1.4" opacity="0.75"/>
          <line x1="267" y1="82" x2="317" y2="82" stroke="#67e8f9" strokeWidth="1.2" opacity="0.65"/>
          <path d="M267,82 Q292,100 317,82 L312,133 Q292,143 272,133 Z" fill="#22d3ee" opacity="0.95"/>
          <polygon points="292,142 268,142 262,155 322,155" fill="#0e7490" opacity="1.0"/>
        </g>

        {/* Wave layer 3 — background, slow */}
        <g opacity="0.2">
          <g className="wave-scroll-vslow" style={{ width: '200%' }}>
            <path d={WAVE} fill="#0891b2" transform="translate(0,152) scale(0.5,0.6)"/>
            <path d={WAVE} fill="#0891b2" transform="translate(360,152) scale(0.5,0.6)"/>
          </g>
        </g>

        {/* Wave layer 2 — mid */}
        <g opacity="0.45">
          <g className="wave-scroll-slow" style={{ width: '200%' }}>
            <path d={WAVE} fill="#0e7490" transform="translate(0,158) scale(0.5,0.65)"/>
            <path d={WAVE} fill="#0e7490" transform="translate(360,158) scale(0.5,0.65)"/>
          </g>
        </g>

        {/* Wave layer 1 — foreground, fast */}
        <g opacity="0.85">
          <g className="wave-scroll" style={{ width: '200%' }}>
            <path d={WAVE} fill="#155e75" transform="translate(0,163) scale(0.5,0.7)"/>
            <path d={WAVE} fill="#155e75" transform="translate(360,163) scale(0.5,0.7)"/>
          </g>
        </g>

        {/* Ocean floor */}
        <rect x="0" y="192" width="360" height="28" fill="#082f49" opacity="0.9"/>

        {/* "Tide rising" subtle vertical arrows on ships */}
        {[72, 180, 292].map((x, i) => (
          <g key={i} opacity={0.25 + i * 0.05}>
            <line x1={x} y1="85" x2={x} y2="70" stroke="#67e8f9" strokeWidth="1" strokeDasharray="2 3"
              style={{ animation: `ship-bob ${3 + i * 0.4}s ${i * 0.5}s ease-in-out infinite` }}/>
          </g>
        ))}
      </svg>
    </div>
  )
}

export function LoginPage() {
  const navigate = useNavigate()
  const setAuth = useAuthStore((s) => s.setAuth)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [providers, setProviders] = useState<AuthProviders | null>(null)
  const [method, setMethod] = useState<'local' | 'ldap'>('local')

  // Coming back from the identity provider: /login#token=…&redirect=…  or  #error=…
  useEffect(() => {
    const h = new URLSearchParams(window.location.hash.slice(1))
    window.history.replaceState(null, '', '/login')
    if (h.get('error')) setError(h.get('error')!)
    const t = h.get('token')
    if (t) {
      localStorage.setItem('token', t)
      getMe()
        .then((u) => {
          setAuth(t, u)
          const to = h.get('redirect') || '/'
          navigate(to.startsWith('/') && !to.startsWith('//') ? to : '/')
        })
        .catch(() => setError('Sign-in failed'))
    }
    getAuthProviders()
      .then((p) => {
        setProviders(p)
        if (!p.local?.enabled && p.ldap?.enabled) setMethod('ldap')
      })
      .catch(() => setProviders({ local: { enabled: true } }))
  }, [])

  const passwordMethods = (['local', 'ldap'] as const).filter((m) => providers?.[m]?.enabled)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setLoading(true)
    try {
      const { token, user } = await login(username, password, passwordMethods.length > 1 ? method : undefined)
      setAuth(token, user)
      navigate('/')
    } catch (err: any) {
      setError(err.response?.data?.error ?? 'Login failed')
    } finally {
      setLoading(false)
    }
  }

  return (
    <div className="min-h-screen flex bg-[#060d14]">

      {/* ── Left panel: animated storytelling ── */}
      <div className="hidden lg:flex flex-col flex-1 relative overflow-hidden border-r border-[#0e2030]"
        style={{ background: 'radial-gradient(ellipse at 50% 60%, #071e2e 0%, #060d14 70%)' }}>

        {/* Grid overlay */}
        <div className="absolute inset-0 bg-[linear-gradient(rgba(6,182,212,0.025)_1px,transparent_1px),linear-gradient(90deg,rgba(6,182,212,0.025)_1px,transparent_1px)] bg-[size:48px_48px]" />

        {/* Top glow */}
        <div className="absolute top-0 left-1/2 -translate-x-1/2 w-96 h-64 bg-cyan-500/5 rounded-full blur-3xl pointer-events-none" />

        <div className="relative flex flex-col items-center justify-center flex-1 px-12">
          {/* Logo mark */}
          <div className="login-fade-1 flex items-center gap-3 mb-10">
            <div className="w-10 h-10 rounded-xl bg-cyan-600 flex items-center justify-center shadow-lg shadow-cyan-900/50">
              <svg width="22" height="22" viewBox="0 0 24 24" fill="none">
                <line x1="4.5" y1="4" x2="4.5" y2="11" stroke="white" strokeWidth="0.8" opacity="0.7"/>
                <line x1="1.5" y1="5" x2="7.5" y2="5" stroke="white" strokeWidth="0.7" opacity="0.6"/>
                <path d="M1.5,5 Q4.5,7.5 7.5,5 L7,10 Q4.5,11 2,10 Z" fill="white" opacity="0.95"/>
                <path d="M1 11 Q4.5 12.5 8 11 L7.5 12.5 L0.5 12.5 Z" fill="white"/>
                <line x1="12" y1="5.5" x2="12" y2="11" stroke="white" strokeWidth="0.8" opacity="0.55"/>
                <line x1="9.5" y1="6.5" x2="14.5" y2="6.5" stroke="white" strokeWidth="0.7" opacity="0.5"/>
                <path d="M9.5,6.5 Q12,8.5 14.5,6.5 L14,10.5 Q12,11.5 10,10.5 Z" fill="white" opacity="0.72"/>
                <path d="M9 11 Q12 12.5 15 11 L14.5 12.5 L9.5 12.5 Z" fill="white" opacity="0.85"/>
                <line x1="19.5" y1="7" x2="19.5" y2="11" stroke="white" strokeWidth="0.8" opacity="0.4"/>
                <line x1="17.5" y1="7.5" x2="21.5" y2="7.5" stroke="white" strokeWidth="0.7" opacity="0.35"/>
                <path d="M17.5,7.5 Q19.5,9 21.5,7.5 L21,10.5 Q19.5,11.5 18,10.5 Z" fill="white" opacity="0.5"/>
                <path d="M17 11 Q19.5 12 22 11 L21.5 12.5 L17.5 12.5 Z" fill="white" opacity="0.65"/>
                <path d="M0.5 14 Q4 12.5 7.5 14 Q10.5 15.5 12 14 Q13.5 12.5 16.5 14 Q20 15.5 23.5 14" stroke="white" strokeWidth="1.4" strokeLinecap="round" fill="none"/>
              </svg>
            </div>
            <span className="text-2xl font-bold text-white tracking-wide">Kubetide</span>
          </div>

          {/* Animated fleet scene */}
          <div className="login-fade-2 w-full max-w-md">
            <TideScene />
          </div>

          {/* Headline */}
          <div className="login-fade-2 text-center mt-6 mb-10">
            <h2 className="text-3xl font-bold text-white leading-tight">
              A rising tide<br/>
              <span className="text-cyan-400">lifts all ships</span>
            </h2>
            <p className="text-slate-400 mt-3 text-sm max-w-xs mx-auto leading-relaxed">
              Upgrade your entire Kubernetes fleet — k3s and RKE2 — safely and in unison.
            </p>
          </div>

          {/* Feature bullets */}
          <div className="login-fade-3 grid grid-cols-1 gap-3 w-full max-w-xs">
            {[
              { icon: Layers, label: 'Multi-distro',    desc: 'k3s · RKE2' },
              { icon: Zap,    label: 'Automated upgrades', desc: 'SUC-powered, zero-touch' },
              { icon: Eye,    label: 'Real-time logs',  desc: 'Live WebSocket streaming' },
            ].map(({ icon: Icon, label, desc }) => (
              <div key={label} className="flex items-center gap-3 px-4 py-2.5 rounded-xl bg-white/[0.03] border border-white/[0.06]">
                <div className="w-7 h-7 rounded-lg bg-cyan-600/20 flex items-center justify-center flex-shrink-0">
                  <Icon size={13} className="text-cyan-400" />
                </div>
                <div>
                  <p className="text-xs font-semibold text-slate-200">{label}</p>
                  <p className="text-[11px] text-slate-500">{desc}</p>
                </div>
              </div>
            ))}
          </div>
        </div>

        {/* Bottom version tag */}
        <p className="relative text-center text-[11px] text-slate-700 pb-5">
          Open Source · Apache-2.0
        </p>
      </div>

      {/* ── Right panel: login form ── */}
      <div className="flex flex-1 lg:flex-none lg:w-[420px] items-center justify-center p-8 bg-[#060d14]">
        <div className="w-full max-w-sm">

          {/* Mobile logo (hidden on lg) */}
          <div className="flex lg:hidden justify-center mb-8">
            <div className="flex items-center gap-2.5">
              <div className="w-9 h-9 rounded-xl bg-cyan-600 flex items-center justify-center shadow-lg shadow-cyan-900/40">
                <svg width="20" height="20" viewBox="0 0 24 24" fill="none">
                  <line x1="4.5" y1="4" x2="4.5" y2="11" stroke="white" strokeWidth="0.8" opacity="0.7"/>
                  <line x1="1.5" y1="5" x2="7.5" y2="5" stroke="white" strokeWidth="0.7" opacity="0.6"/>
                  <path d="M1.5,5 Q4.5,7.5 7.5,5 L7,10 Q4.5,11 2,10 Z" fill="white" opacity="0.95"/>
                  <path d="M1 11 Q4.5 12.5 8 11 L7.5 12.5 L0.5 12.5 Z" fill="white"/>
                  <line x1="12" y1="5.5" x2="12" y2="11" stroke="white" strokeWidth="0.8" opacity="0.55"/>
                  <line x1="9.5" y1="6.5" x2="14.5" y2="6.5" stroke="white" strokeWidth="0.7" opacity="0.5"/>
                  <path d="M9.5,6.5 Q12,8.5 14.5,6.5 L14,10.5 Q12,11.5 10,10.5 Z" fill="white" opacity="0.72"/>
                  <path d="M9 11 Q12 12.5 15 11 L14.5 12.5 L9.5 12.5 Z" fill="white" opacity="0.85"/>
                  <line x1="19.5" y1="7" x2="19.5" y2="11" stroke="white" strokeWidth="0.8" opacity="0.4"/>
                  <line x1="17.5" y1="7.5" x2="21.5" y2="7.5" stroke="white" strokeWidth="0.7" opacity="0.35"/>
                  <path d="M17.5,7.5 Q19.5,9 21.5,7.5 L21,10.5 Q19.5,11.5 18,10.5 Z" fill="white" opacity="0.5"/>
                  <path d="M17 11 Q19.5 12 22 11 L21.5 12.5 L17.5 12.5 Z" fill="white" opacity="0.65"/>
                  <path d="M0.5 14 Q4 12.5 7.5 14 Q10.5 15.5 12 14 Q13.5 12.5 16.5 14 Q20 15.5 23.5 14" stroke="white" strokeWidth="1.4" strokeLinecap="round" fill="none"/>
                </svg>
              </div>
              <span className="text-xl font-bold text-white tracking-wide">Kubetide</span>
            </div>
          </div>

          <div className="login-fade-1">
            <h2 className="text-xl font-bold text-white mb-1">Welcome back</h2>
            <p className="text-slate-500 text-sm mb-8">Sign in to manage your fleet</p>
          </div>

          {providers?.oidc?.enabled && (
            <div className="login-fade-2 mb-6">
              <a
                href={oidcLoginURL()}
                className="w-full flex items-center justify-center gap-2 py-2.5 px-4 rounded-xl border border-cyan-600/40 bg-cyan-600/10 hover:bg-cyan-600/20 text-cyan-300 text-sm font-semibold transition-all"
              >
                <KeyRound size={15} /> Sign in with {providers.oidc.label || 'SSO'}
              </a>
              {passwordMethods.length > 0 && (
                <div className="flex items-center gap-3 mt-6 text-[11px] uppercase tracking-wider text-slate-600">
                  <div className="flex-1 h-px bg-[#1a3040]" /> or <div className="flex-1 h-px bg-[#1a3040]" />
                </div>
              )}
            </div>
          )}

          {passwordMethods.length > 1 && (
            <div className="login-fade-2 grid grid-cols-2 gap-1 p-1 mb-5 rounded-xl bg-[#0a1828] border border-[#1a3040]">
              {passwordMethods.map((m) => (
                <button key={m} type="button" onClick={() => setMethod(m)}
                  className={`py-1.5 rounded-lg text-xs font-medium transition-all ${method === m ? 'bg-cyan-600/20 text-cyan-300' : 'text-slate-500 hover:text-slate-300'}`}>
                  {providers?.[m]?.label || (m === 'ldap' ? 'Directory (LDAP)' : 'Local account')}
                </button>
              ))}
            </div>
          )}

          {error && passwordMethods.length === 0 && (
            <div className="flex items-center gap-2 p-3 rounded-lg bg-red-900/20 border border-red-800/40 text-red-400 text-sm">
              <AlertCircle size={14} className="flex-shrink-0" />
              {error}
            </div>
          )}

          {passwordMethods.length > 0 && (
          <form onSubmit={handleSubmit} className="space-y-5 login-fade-2">
            <div>
              <label className="label">Username</label>
              <input
                className="input border-[#1a3040] bg-[#0a1828] focus:border-cyan-500 focus:ring-cyan-500/30"
                type="text"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                autoFocus
                autoComplete="username"
                placeholder={method === 'ldap' ? 'directory user' : 'admin'}
                required
              />
            </div>
            <div>
              <label className="label">Password</label>
              <input
                className="input border-[#1a3040] bg-[#0a1828] focus:border-cyan-500 focus:ring-cyan-500/30"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="current-password"
                placeholder="••••••••"
                required
              />
            </div>

            {error && (
              <div className="flex items-center gap-2 p-3 rounded-lg bg-red-900/20 border border-red-800/40 text-red-400 text-sm">
                <AlertCircle size={14} className="flex-shrink-0" />
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={loading}
              className="w-full flex items-center justify-center gap-2 py-2.5 px-4 rounded-xl bg-cyan-600 hover:bg-cyan-500 active:scale-[0.98] text-white text-sm font-semibold transition-all disabled:opacity-50 shadow-lg shadow-cyan-900/30"
            >
              {loading ? (
                <span className="flex items-center gap-2">
                  <svg className="animate-spin" width="14" height="14" viewBox="0 0 24 24" fill="none">
                    <circle cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="3" opacity="0.3"/>
                    <path d="M12 2 A10 10 0 0 1 22 12" stroke="currentColor" strokeWidth="3" strokeLinecap="round"/>
                  </svg>
                  Signing in...
                </span>
              ) : (
                <>Sign in <ArrowRight size={15} /></>
              )}
            </button>
          </form>
          )}

          <p className="login-fade-3 text-center text-xs text-slate-700 mt-8">
            Kubetide · k3s · RKE2 · Kubernetes
          </p>
        </div>
      </div>

    </div>
  )
}
