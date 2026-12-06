import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { getIntelligence } from '../api/client'
import type { IntelAssessment, Readiness, Severity } from '../api/types'
import { Layout } from '../components/Layout'
import { STATUS, relativeTime } from '../components/viz'
import { useIsAdmin } from '../stores/auth'
import {
  AlertOctagon, AlertTriangle, ArrowRight, Brain, CheckCircle2, ChevronDown, ChevronRight, CircleSlash, HelpCircle, Info,
  Layers, Loader2, ShieldAlert, Sparkles,
} from 'lucide-react'

export const READINESS: Record<Readiness, { label: string; color: string; icon: typeof Info; hint: string }> = {
  ready:       { label: 'Ready', color: STATUS.good, icon: CheckCircle2, hint: 'can be upgraded now' },
  caution:     { label: 'Caution', color: STATUS.warning, icon: AlertTriangle, hint: 'can be upgraded — read the findings first' },
  blocked:     { label: 'Blocked', color: STATUS.critical, icon: AlertOctagon, hint: 'fix the critical findings first' },
  up_to_date:  { label: 'Up to date', color: '#338ced', icon: Sparkles, hint: 'nothing newer to go to' },
  unsupported: { label: 'Not upgradable', color: STATUS.neutral, icon: CircleSlash, hint: 'Kubetide cannot upgrade it' },
  unknown:     { label: 'Unknown', color: STATUS.neutral, icon: HelpCircle, hint: 'not observed yet' },
}

const SEV: Record<Severity, { color: string; icon: typeof Info }> = {
  critical: { color: STATUS.critical, icon: AlertOctagon },
  warning: { color: STATUS.warning, icon: AlertTriangle },
  info: { color: '#64748b', icon: Info },
}

export function ReadinessPill({ r }: { r: Readiness }) {
  const st = READINESS[r] ?? READINESS.unknown
  return (
    <span title={st.hint} className="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium"
      style={{ borderColor: `${st.color}55`, background: `${st.color}14`, color: '#e2e8f0' }}>
      <st.icon size={12} style={{ color: st.color }} /> {st.label}
    </span>
  )
}

export function IntelligencePage() {
  const isAdmin = useIsAdmin()
  const navigate = useNavigate()
  const [filter, setFilter] = useState<Readiness | 'all'>('all')
  const { data, isLoading, error } = useQuery({ queryKey: ['intelligence'], queryFn: getIntelligence, refetchInterval: 30_000 })
  const byId = Object.fromEntries((data?.clusters ?? []).map(c => [c.cluster_id, c]))
  const shown = (data?.clusters ?? []).filter(c => filter === 'all' || c.readiness === filter)

  const createBatch = () => {
    if (!data) return
    const waves = data.rollout.map(w => w.clusters)
    navigate('/batches/new', { state: { waves, from: 'intelligence' } })
  }

  return (
    <Layout>
      <div className="mx-auto max-w-[1400px] space-y-6 p-8">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-white"><Brain size={22} className="text-cyan-400" /> Upgrade intelligence</h1>
            <p className="mt-1 text-sm text-slate-500">
              Which clusters are ready, where they can go, what is at risk, and in what order — from the inventory, refreshed continuously
            </p>
          </div>
          {data && <p className="text-[11px] text-slate-600">{data.releases_note} · assessed {relativeTime(data.generated_at)}</p>}
        </div>

        {isLoading && <div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>}
        {error && <div className="card text-sm text-red-400">Could not load the assessment.</div>}

        {data && (
          <>
            {/* summary tiles — also filters */}
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4 xl:grid-cols-7">
              <Tile label="Clusters" value={data.summary.total} active={filter === 'all'} onClick={() => setFilter('all')} />
              {(['ready', 'caution', 'blocked', 'up_to_date', 'unsupported'] as Readiness[]).map(r => (
                <Tile key={r} label={READINESS[r].label} value={(data.summary as any)[r]} color={READINESS[r].color}
                  active={filter === r} onClick={() => setFilter(filter === r ? 'all' : r)} />
              ))}
              <Tile label="Out of support" value={data.summary.out_of_support} color={data.summary.out_of_support ? STATUS.serious : undefined} />
            </div>

            {/* rollout plan */}
            <div className="card">
              <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
                <div>
                  <h2 className="flex items-center gap-2 text-sm font-semibold text-white"><Layers size={15} className="text-cyan-400" /> Suggested rollout order</h2>
                  <p className="mt-0.5 text-xs text-slate-500">Lower environments first, then one production cluster as a canary. Blocked clusters are left out.</p>
                </div>
                {isAdmin && data.rollout.length > 0 && (
                  <button onClick={createBatch} className="btn-primary btn-sm">Create batch from this plan <ArrowRight size={13} /></button>
                )}
              </div>
              {data.rollout.length === 0 ? (
                <p className="text-sm text-slate-500">No cluster is ready to upgrade right now.</p>
              ) : (
                <div className="flex flex-wrap items-stretch gap-2">
                  {data.rollout.map((w, i) => (
                    <div key={w.number} className="flex items-center gap-2">
                      <div className="min-w-[180px] rounded-xl border border-white/[0.06] bg-white/[0.02] p-3">
                        <p className="text-[11px] uppercase tracking-wider text-slate-500">Wave {w.number}</p>
                        <p className="text-sm font-medium text-white">{w.label}</p>
                        <p className="mb-2 text-[11px] text-slate-500">{w.reason}</p>
                        <div className="flex flex-wrap gap-1">
                          {w.clusters.map(id => (
                            <Link key={id} to={`/clusters/${id}`} className="rounded bg-white/5 px-1.5 py-0.5 text-[11px] text-slate-300 hover:text-cyan-300">
                              {byId[id]?.name ?? id}
                            </Link>
                          ))}
                        </div>
                      </div>
                      {i < data.rollout.length - 1 && <ChevronRight size={16} className="text-slate-600" />}
                    </div>
                  ))}
                </div>
              )}
              {data.excluded.length > 0 && (
                <p className="mt-3 text-xs text-slate-500">
                  Left out (blocked): {data.excluded.map(id => byId[id]?.name ?? id).join(', ')}
                </p>
              )}
            </div>

            {/* per cluster */}
            <div className="space-y-2">
              <p className="text-[11px] uppercase tracking-wider text-slate-500">Clusters · most urgent first</p>
              {shown.map(a => <ClusterRow key={a.cluster_id} a={a} />)}
              {shown.length === 0 && <p className="text-sm text-slate-500">No cluster in this state.</p>}
            </div>
          </>
        )}
      </div>
    </Layout>
  )
}

function Tile({ label, value, color, active, onClick }: { label: string; value: number; color?: string; active?: boolean; onClick?: () => void }) {
  return (
    <button onClick={onClick} disabled={!onClick}
      className={`rounded-xl border p-3 text-left transition-all ${active ? 'border-cyan-600/40 bg-cyan-600/10' : 'border-[#1f2937] bg-[#0f1723]'} ${onClick ? 'hover:border-slate-600' : 'cursor-default'}`}>
      <p className="text-[11px] uppercase tracking-wider text-slate-500">{label}</p>
      <p className="mt-1 text-2xl font-semibold tabular-nums" style={{ color: value && color ? color : '#e2e8f0' }}>{value}</p>
    </button>
  )
}

function ClusterRow({ a }: { a: IntelAssessment }) {
  const [open, setOpen] = useState(false)
  const crit = a.findings.filter(f => f.severity === 'critical').length
  return (
    <div className="overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723]">
      <button onClick={() => setOpen(!open)} className="flex w-full flex-wrap items-center gap-4 px-5 py-3.5 text-left hover:bg-white/[0.02]">
        {open ? <ChevronDown size={14} className="text-slate-500" /> : <ChevronRight size={14} className="text-slate-500" />}
        <div className="min-w-[200px] flex-1">
          <p className="font-medium text-white">{a.name}</p>
          <p className="text-[11px] text-slate-500">
            <span className="capitalize">{a.environment}</span>{a.environment_guessed && ' (guessed from the name)'} · {a.distro} · {a.nodes} node{a.nodes === 1 ? '' : 's'}
          </p>
        </div>
        <ReadinessPill r={a.readiness} />
        <div className="w-56 text-xs">
          {a.current_version ? (
            <p className="font-mono text-slate-300">
              {a.current_version}
              {a.recommended_target && <><ArrowRight size={11} className="mx-1 inline text-slate-500" /><span className="text-cyan-300">{a.recommended_target}</span></>}
            </p>
          ) : <p className="text-slate-600">—</p>}
          <p className="text-[11px] text-slate-500">
            {a.minors_behind > 0 ? `${a.minors_behind} minor${a.minors_behind > 1 ? 's' : ''} behind · ${a.hops_to_latest} upgrade${a.hops_to_latest > 1 ? 's' : ''} to latest` : a.current_version ? 'on the latest minor' : ''}
            {a.current_version && !a.supported && <span className="ml-1 text-orange-300">· out of support</span>}
          </p>
        </div>
        <div className="w-40 text-xs">
          {crit > 0 ? <p className="text-red-300">{crit} critical finding{crit > 1 ? 's' : ''}</p>
            : a.findings.length > 0 ? <p className="text-slate-400">{a.findings.length} finding{a.findings.length > 1 ? 's' : ''}</p>
            : <p className="text-slate-600">no findings</p>}
          <p className="text-[11px] text-slate-500">{a.workload_risks.length ? `${a.workload_risks.length}+ workload risks` : ''}</p>
        </div>
        <div className="w-16 text-right" title={a.urgency_reasons.join('\n')}>
          <p className="text-[10px] uppercase tracking-wider text-slate-600">urgency</p>
          <p className="text-sm font-semibold tabular-nums text-slate-200">{a.urgency}</p>
        </div>
      </button>
      {open && <AssessmentDetail a={a} />}
    </div>
  )
}

export function AssessmentDetail({ a }: { a: IntelAssessment }) {
  return (
    <div className="grid gap-6 border-t border-white/5 px-5 py-5 lg:grid-cols-2">
      <section className="space-y-3">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">Findings</h3>
        {a.findings.length === 0 && <p className="text-sm text-slate-500">Nothing stands in the way.</p>}
        {a.findings.map((f, i) => {
          const s = SEV[f.severity] ?? SEV.info
          return (
            <div key={i} className="flex gap-2.5">
              <s.icon size={14} className="mt-0.5 flex-shrink-0" style={{ color: s.color }} />
              <div className="text-sm">
                <p className="text-slate-200">{f.title}</p>
                {f.detail && <p className="text-xs text-slate-500">{f.detail}</p>}
                {f.fix && <p className="text-xs text-cyan-300/80">→ {f.fix}</p>}
              </div>
            </div>
          )
        })}
        {a.recommended_target && (
          <>
            <h3 className="pt-2 text-xs font-semibold uppercase tracking-wider text-slate-400">Version</h3>
            <p className="text-sm text-slate-300">
              Next: <span className="font-mono text-cyan-300">{a.recommended_target}</span>
              <span className="text-xs text-slate-500"> — {a.target_reason}</span>
            </p>
            {a.candidates.length > 1 && <p className="text-xs text-slate-500">Also possible: {a.candidates.slice(1).join(', ')}</p>}
            {a.urgency_reasons.length > 0 && <p className="text-xs text-slate-500">Why soon: {a.urgency_reasons.join('; ')}</p>}
          </>
        )}
        <h3 className="pt-2 text-xs font-semibold uppercase tracking-wider text-slate-400">Workloads at risk during the upgrade</h3>
        {a.workload_risks.length === 0 ? (
          <p className="text-sm text-slate-500">{a.stats_at ? 'None found.' : 'Not analysed yet.'}</p>
        ) : (
          <div className="max-h-64 overflow-y-auto rounded-lg border border-white/5">
            <table className="w-full text-xs">
              <tbody>
                {a.workload_risks.map((r, i) => (
                  <tr key={i} className="border-b border-white/[0.04] last:border-0">
                    <td className="px-3 py-1.5"><span style={{ color: (SEV[r.severity] ?? SEV.info).color }}>●</span></td>
                    <td className="py-1.5 pr-3 text-slate-300">{r.namespace}/<span className="text-white">{r.name}</span><span className="text-slate-600"> {r.object}</span></td>
                    <td className="py-1.5 pr-3 text-slate-500">{r.detail}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="space-y-3">
        <h3 className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-slate-400"><ShieldAlert size={13} /> If it goes wrong</h3>
        <div className="flex flex-wrap gap-1.5 text-[11px]">
          <Chip on>{a.stop_plan.strategy === 'canary' ? 'canary: one node first' : 'rolling'}</Chip>
          <Chip on={a.stop_plan.stop_on_failure}>stop on failure</Chip>
          <Chip on={a.stop_plan.health_check}>health check</Chip>
          <Chip on={a.stop_plan.fail_on_regression}>fail on regression</Chip>
        </div>
        <Steps title="Before" items={a.stop_plan.before_upgrade} />
        <Steps title="On failure Kubetide" items={a.stop_plan.on_failure} />
        <Steps title="To recover" items={a.stop_plan.recovery} />
        <Link to={`/clusters/${a.cluster_id}`} className="inline-flex items-center gap-1 text-xs text-cyan-400 hover:text-cyan-300">Open cluster <ArrowRight size={12} /></Link>
      </section>
    </div>
  )
}

function Chip({ on, children }: { on?: boolean; children: React.ReactNode }) {
  return <span className={`rounded-md border px-2 py-0.5 ${on ? 'border-emerald-700/40 bg-emerald-900/20 text-emerald-300' : 'border-white/10 text-slate-500 line-through'}`}>{children}</span>
}

function Steps({ title, items }: { title: string; items: string[] }) {
  if (!items?.length) return null
  return (
    <div>
      <p className="mb-1 text-[11px] text-slate-500">{title}</p>
      <ol className="list-decimal space-y-1 pl-5 text-xs text-slate-300 marker:text-slate-600">
        {items.map((s, i) => <li key={i}>{s}</li>)}
      </ol>
    </div>
  )
}
