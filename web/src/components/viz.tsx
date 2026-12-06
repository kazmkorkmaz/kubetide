import { useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import type { Cluster, PodPhaseCounts } from '../api/types'
import { DISTRO_ORDER, distroMeta, shortVersion } from '../api/distro'

// ── Tokens ───────────────────────────────────────────────────────────────────
// Status palette is reserved for state (never series identity) and always ships with a label.
export const STATUS = {
  good: '#0aac23',
  warning: '#fbb315',
  serious: '#f18a59',
  critical: '#dc3c3d',
  neutral: '#475569',
} as const

export const TRACK = '#1e293b'

export function usageStatus(pct: number): keyof typeof STATUS {
  if (pct >= 95) return 'critical'
  if (pct >= 85) return 'serious'
  if (pct >= 70) return 'warning'
  return 'good'
}

// ── Formatters ───────────────────────────────────────────────────────────────

export function fmtCPU(milli: number) {
  if (milli < 0) return '—'
  if (milli < 1000) return `${Math.round(milli)}m`
  const cores = milli / 1000
  return `${cores >= 10 ? cores.toFixed(0) : cores.toFixed(1)} cores`
}

export function fmtBytes(b: number) {
  if (b < 0) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  let v = b
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

export function pct(part: number, total: number) {
  if (total <= 0 || part < 0) return 0
  return Math.min(100, (part / total) * 100)
}

export function relativeTime(iso?: string) {
  if (!iso) return '—'
  const diff = Date.now() - new Date(iso).getTime()
  if (diff < 0) return 'just now'
  const mins = Math.floor(diff / 60_000)
  const hours = Math.floor(diff / 3_600_000)
  const days = Math.floor(diff / 86_400_000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  if (hours < 24) return `${hours}h ago`
  return `${days}d ago`
}

export function age(iso?: string) {
  if (!iso) return '—'
  const diff = Date.now() - new Date(iso).getTime()
  const hours = Math.floor(diff / 3_600_000)
  const days = Math.floor(hours / 24)
  if (days >= 1) return `${days}d ${hours % 24}h`
  const mins = Math.floor(diff / 60_000)
  return hours >= 1 ? `${hours}h ${mins % 60}m` : `${mins}m`
}

// ── Tooltip ──────────────────────────────────────────────────────────────────

export function Tip({ content, children, className = '' }: { content: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={`relative group/tip ${className}`}>
      {children}
      <div className="pointer-events-none absolute z-30 left-1/2 -translate-x-1/2 bottom-full mb-2 opacity-0 group-hover/tip:opacity-100 transition-opacity duration-100">
        <div className="whitespace-nowrap rounded-lg border border-white/10 bg-[#0b1220] px-3 py-2 text-xs text-slate-200 shadow-xl shadow-black/40">
          {content}
        </div>
      </div>
    </div>
  )
}

// ── Distro badge ─────────────────────────────────────────────────────────────

export function DistroBadge({ distro, size = 'sm' }: { distro?: string; size?: 'sm' | 'md' }) {
  const m = distroMeta(distro)
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md border border-white/10 bg-white/[0.03] font-medium text-slate-200 ${
        size === 'md' ? 'px-2.5 py-1 text-xs' : 'px-1.5 py-0.5 text-[11px]'
      }`}
    >
      <span className="h-2 w-2 rounded-sm" style={{ background: m.color }} />
      {m.label}
    </span>
  )
}

// ── Meter ────────────────────────────────────────────────────────────────────

/**
 * Horizontal usage meter. The fill is live usage (status-colored), the white tick marks
 * scheduled requests. When usage is unknown the fill shows requests in neutral gray.
 */
export function Meter({
  label, usage, requests, total, format, compact = false,
}: {
  label: string
  usage: number
  requests: number
  total: number
  format: (n: number) => string
  compact?: boolean
}) {
  const hasUsage = usage >= 0
  const usedPct = pct(hasUsage ? usage : requests, total)
  const reqPct = pct(requests, total)
  const st = usageStatus(usedPct)
  const fill = hasUsage ? STATUS[st] : STATUS.neutral

  return (
    <Tip
      className="w-full"
      content={
        <div className="space-y-1">
          <p className="font-semibold text-white">{label}</p>
          <p><span className="text-slate-400">Usage</span> {hasUsage ? `${format(usage)} (${usedPct.toFixed(0)}%)` : 'metrics unavailable'}</p>
          <p><span className="text-slate-400">Requests</span> {format(requests)} ({reqPct.toFixed(0)}%)</p>
          <p><span className="text-slate-400">Allocatable</span> {format(total)}</p>
        </div>
      }
    >
      <div className={`flex items-baseline justify-between ${compact ? 'mb-1' : 'mb-1.5'}`}>
        <span className={`${compact ? 'text-[10px]' : 'text-xs'} text-slate-400`}>{label}</span>
        <span className={`${compact ? 'text-[10px]' : 'text-xs'} tabular-nums text-slate-300`}>
          {hasUsage ? `${usedPct.toFixed(0)}%` : `${reqPct.toFixed(0)}% req`}
          {!compact && <span className="text-slate-500"> · {format(hasUsage ? usage : requests)} / {format(total)}</span>}
        </span>
      </div>
      <div className={`relative w-full rounded-full ${compact ? 'h-1.5' : 'h-2'}`} style={{ background: TRACK }}>
        <div className="absolute inset-y-0 left-0 rounded-full transition-[width] duration-500" style={{ width: `${usedPct}%`, background: fill }} />
        {hasUsage && requests > 0 && (
          <div className="absolute -top-0.5 -bottom-0.5 w-0.5 rounded-full bg-slate-200/80" style={{ left: `calc(${reqPct}% - 1px)` }} />
        )}
      </div>
    </Tip>
  )
}

// ── Pod phase bar ────────────────────────────────────────────────────────────

const PHASES: { key: keyof PodPhaseCounts; label: string; color: string }[] = [
  { key: 'running', label: 'Running', color: STATUS.good },
  { key: 'pending', label: 'Pending', color: STATUS.warning },
  { key: 'failed', label: 'Failed', color: STATUS.critical },
  { key: 'unknown', label: 'Unknown', color: STATUS.serious },
  { key: 'succeeded', label: 'Completed', color: STATUS.neutral },
]

export function PodPhaseBar({ pods }: { pods: PodPhaseCounts }) {
  const total = PHASES.reduce((s, p) => s + (pods[p.key] ?? 0), 0)
  const present = PHASES.filter(p => (pods[p.key] ?? 0) > 0)
  return (
    <div>
      <div className="flex h-2.5 w-full gap-[2px] rounded-full" style={{ background: total ? undefined : TRACK }}>
        {present.map((p, i) => (
          <div key={p.key} className="h-full" style={{ width: `${pct(pods[p.key], total)}%`, minWidth: 4 }}>
            <Tip className="h-full" content={`${p.label}: ${pods[p.key]} (${pct(pods[p.key], total).toFixed(0)}%)`}>
              <div
                className={`h-2.5 ${i === 0 ? 'rounded-l-full' : ''} ${i === present.length - 1 ? 'rounded-r-full' : ''}`}
                style={{ background: p.color }}
              />
            </Tip>
          </div>
        ))}
      </div>
      <div className="mt-2.5 flex flex-wrap gap-x-4 gap-y-1">
        {PHASES.filter(p => p.key === 'running' || pods[p.key] > 0).map(p => (
          <span key={p.key} className="inline-flex items-center gap-1.5 text-xs text-slate-400">
            <span className="h-2 w-2 rounded-sm" style={{ background: p.color }} />
            {p.label} <span className="tabular-nums text-slate-200">{pods[p.key] ?? 0}</span>
          </span>
        ))}
      </div>
    </div>
  )
}

// ── Stat tile ────────────────────────────────────────────────────────────────

export function StatTile({
  label, value, sub, icon, tone = 'default', children,
}: {
  label: string
  value: ReactNode
  sub?: ReactNode
  icon?: ReactNode
  tone?: 'default' | 'good' | 'warning' | 'critical'
  children?: ReactNode
}) {
  const toneCls = {
    default: 'text-slate-400 bg-white/[0.03] border-white/10',
    good: 'text-emerald-400 bg-emerald-500/10 border-emerald-500/20',
    warning: 'text-amber-400 bg-amber-500/10 border-amber-500/20',
    critical: 'text-red-400 bg-red-500/10 border-red-500/20',
  }[tone]
  return (
    <div className="rounded-2xl border border-[#1f2937] bg-[#0f1723] p-5">
      <div className="flex items-start justify-between gap-3">
        <p className="text-[11px] font-medium uppercase tracking-wider text-slate-500">{label}</p>
        {icon && <div className={`flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-lg border ${toneCls}`}>{icon}</div>}
      </div>
      <div className="mt-1 text-3xl font-semibold tabular-nums tracking-tight text-white">{value}</div>
      {sub && <div className="mt-1 text-xs text-slate-500">{sub}</div>}
      {children && <div className="mt-4">{children}</div>}
    </div>
  )
}

// ── Version drift (dumbbell) ─────────────────────────────────────────────────

/**
 * One row per cluster on a shared Kubernetes-minor axis. The filled dot is the running
 * version (distro color), the ring is that distro's latest stable minor, the line between
 * them is the drift.
 */
export function VersionDrift({ clusters }: { clusters: Cluster[] }) {
  const [hover, setHover] = useState<string | null>(null)
  const rows = clusters
    .filter(c => c.current_version)
    .map(c => ({ c, cur: minorOf(c.current_version), stable: minorOf(c.latest_stable || c.current_version) }))
    .filter(r => r.cur > 0)
    .sort((a, b) => (b.stable - b.cur) - (a.stable - a.cur) || a.c.name.localeCompare(b.c.name))

  if (rows.length === 0) {
    return <p className="py-8 text-center text-sm text-slate-500">No version data yet</p>
  }

  const lo = Math.min(...rows.map(r => Math.min(r.cur, r.stable))) - 1
  const hi = Math.max(...rows.map(r => Math.max(r.cur, r.stable))) + 1
  const ticks: number[] = []
  for (let m = lo; m <= hi; m++) ticks.push(m)
  const x = (m: number) => ((m - lo) / (hi - lo)) * 100
  const distros = DISTRO_ORDER.filter(d => rows.some(r => r.c.distro === d))

  return (
    <div>
      <div className="space-y-0.5">
        {rows.map(({ c, cur, stable }) => {
          const color = distroMeta(c.distro).color
          const behind = Math.max(0, stable - cur)
          const active = hover === c.id
          return (
            <Link
              key={c.id}
              to={`/clusters/${c.id}`}
              onMouseEnter={() => setHover(c.id)}
              onMouseLeave={() => setHover(null)}
              className={`grid grid-cols-[9rem_1fr_7.5rem] items-center gap-3 rounded-lg px-2 py-2 transition-colors ${active ? 'bg-white/[0.04]' : ''}`}
            >
              <span className="truncate text-xs font-medium text-slate-200" title={c.name}>{c.name}</span>
              <div className="relative h-5">
                {/* gridlines */}
                {ticks.map(t => (
                  <div key={t} className="absolute inset-y-0 w-px bg-white/[0.05]" style={{ left: `${x(t)}%` }} />
                ))}
                {/* drift line */}
                {behind > 0 && (
                  <div
                    className="absolute top-1/2 h-0.5 -translate-y-1/2 rounded-full"
                    style={{ left: `${x(cur)}%`, width: `${x(stable) - x(cur)}%`, background: color, opacity: 0.45 }}
                  />
                )}
                {/* stable ring */}
                <div
                  className="absolute top-1/2 h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 bg-[#0f1723]"
                  style={{ left: `${x(stable)}%`, borderColor: color }}
                />
                {/* current dot */}
                <div
                  className="absolute top-1/2 h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[#0f1723]"
                  style={{ left: `${x(cur)}%`, background: color }}
                />
                {active && (
                  <div className="pointer-events-none absolute bottom-full z-20 mb-1 -translate-x-1/2 whitespace-nowrap rounded-lg border border-white/10 bg-[#0b1220] px-3 py-2 text-xs shadow-xl"
                    style={{ left: `${x(cur)}%` }}>
                    <p className="font-semibold text-white">{c.name} <span className="font-normal text-slate-400">· {distroMeta(c.distro).label}</span></p>
                    <p className="text-slate-300">Running <span className="font-mono">{c.current_version}</span></p>
                    <p className="text-slate-300">Stable <span className="font-mono">{c.latest_stable || '—'}</span></p>
                  </div>
                )}
              </div>
              <span className={`whitespace-nowrap text-right text-xs tabular-nums ${behind === 0 ? 'text-slate-400' : 'text-slate-200'}`}>
                {behind === 0 ? 'current' : `${behind} minor${behind > 1 ? 's' : ''} behind`}
              </span>
            </Link>
          )
        })}
      </div>
      {/* axis */}
      <div className="grid grid-cols-[9rem_1fr_7.5rem] gap-3 px-2 pt-1">
        <span />
        <div className="relative h-4 border-t border-white/10">
          {ticks.map(t => (
            <span key={t} className="absolute top-1 -translate-x-1/2 font-mono text-[10px] text-slate-500" style={{ left: `${x(t)}%` }}>
              1.{t}
            </span>
          ))}
        </div>
        <span />
      </div>
      {/* legend */}
      <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-1.5 px-2 text-xs text-slate-400">
        {distros.map(d => (
          <span key={d} className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-full" style={{ background: distroMeta(d).color }} />
            {distroMeta(d).label}
          </span>
        ))}
        <span className="ml-auto inline-flex items-center gap-3 text-slate-500">
          <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-full bg-slate-400" /> running</span>
          <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-full border-2 border-slate-400" /> latest stable</span>
        </span>
      </div>
    </div>
  )
}

function minorOf(v: string) {
  const m = v.match(/^v?\d+\.(\d+)/)
  return m ? parseInt(m[1], 10) : -1
}

// ── Distro mix (segmented bar) ───────────────────────────────────────────────

export function DistroMix({ clusters }: { clusters: Cluster[] }) {
  const counts = DISTRO_ORDER.map(d => ({ d, n: clusters.filter(c => c.distro === d).length })).filter(x => x.n > 0)
  const other = clusters.length - counts.reduce((s, x) => s + x.n, 0)
  if (other > 0) counts.push({ d: 'unknown', n: other })
  const total = clusters.length || 1
  return (
    <div>
      <div className="flex h-2.5 w-full gap-[2px] overflow-hidden rounded-full">
        {counts.map(({ d, n }) => (
          <div key={d} className="h-full" style={{ width: `${(n / total) * 100}%`, background: distroMeta(d).color }}
            title={`${distroMeta(d).label}: ${n}`} />
        ))}
      </div>
      <div className="mt-2.5 flex flex-wrap gap-x-4 gap-y-1">
        {counts.map(({ d, n }) => (
          <span key={d} className="inline-flex items-center gap-1.5 text-xs text-slate-400">
            <span className="h-2 w-2 rounded-sm" style={{ background: distroMeta(d).color }} />
            {distroMeta(d).label} <span className="tabular-nums text-slate-200">{n}</span>
          </span>
        ))}
      </div>
    </div>
  )
}

// ── Connection dot ──

export function ConnDot({ status }: { status: string }) {
  const color = status === 'connected' ? STATUS.good : status === 'error' ? STATUS.critical : STATUS.neutral
  return (
    <span className="relative flex h-2.5 w-2.5 flex-shrink-0" title={status}>
      {status === 'connected' && <span className="absolute inline-flex h-full w-full animate-ping rounded-full opacity-30" style={{ background: color }} />}
      <span className="relative inline-flex h-2.5 w-2.5 rounded-full" style={{ background: color }} />
    </span>
  )
}

export { shortVersion }
