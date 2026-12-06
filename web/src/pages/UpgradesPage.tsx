import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { getUpgrades, getClusters } from '../api/client'
import { Layout } from '../components/Layout'
import { DistroBadge, StatTile, STATUS, TRACK, relativeTime } from '../components/viz'
import { methodMeta, shortVersion } from '../api/distro'
import { JOB_STATUS, duration, parseProgress } from './UpgradeDetailPage'
import type { UpgradeJob } from '../api/types'
import {
  ArrowRight, ArrowUpCircle, CheckCircle2, ChevronRight, Clock, HeartPulse, Layers, Loader2, Search, X,
} from 'lucide-react'

const FILTERS: { id: string; label: string; match: (s: string) => boolean }[] = [
  { id: 'all', label: 'All', match: () => true },
  { id: 'active', label: 'Active', match: s => ['in_progress', 'approved', 'rolling_back'].includes(s) },
  { id: 'pending', label: 'Awaiting approval', match: s => s === 'pending_approval' },
  { id: 'completed', label: 'Completed', match: s => s === 'completed' },
  { id: 'failed', label: 'Failed', match: s => ['failed', 'rejected', 'rolled_back'].includes(s) },
]

export function UpgradesPage() {
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const clusterID = params.get('cluster_id') ?? ''
  const [filter, setFilter] = useState(params.get('status') ?? 'all')
  const [q, setQ] = useState('')

  const { data: upgrades = [], isLoading } = useQuery({
    queryKey: ['upgrades', clusterID],
    queryFn: () => getUpgrades(clusterID || undefined),
    refetchInterval: 5_000,
  })
  const { data: clusters = [] } = useQuery({ queryKey: ['clusters'], queryFn: getClusters, staleTime: 30_000 })

  const count = (id: string) => upgrades.filter(u => FILTERS.find(f => f.id === id)!.match(u.status)).length
  const finished = upgrades.filter(u => u.status === 'completed' || u.status === 'failed')
  const successRate = finished.length ? Math.round((upgrades.filter(u => u.status === 'completed').length / finished.length) * 100) : null
  const durations = upgrades.filter(u => u.status === 'completed' && u.started_at && u.completed_at)
    .map(u => new Date(u.completed_at!).getTime() - new Date(u.started_at!).getTime())
  const avg = durations.length ? durations.reduce((a, b) => a + b, 0) / durations.length : 0

  const needle = q.trim().toLowerCase()
  const rows = upgrades
    .filter(u => FILTERS.find(f => f.id === filter)!.match(u.status))
    .filter(u => !needle || [u.cluster?.name, u.target_version, u.current_version, u.created_by, u.status].some(x => x?.toLowerCase().includes(needle)))
  const pending = upgrades.filter(u => u.status === 'pending_approval')
  const clusterName = clusters.find(c => c.id === clusterID)?.name

  return (
    <Layout>
      <div className="mx-auto max-w-[1400px] space-y-6 p-8">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight text-white">Upgrades</h1>
            <p className="mt-1 text-sm text-slate-500">Every upgrade job across the fleet — approvals, live runs and history</p>
          </div>
          <div className="flex gap-2">
            <Link to="/batches/new" className="btn-secondary btn-sm admin-only"><Layers size={13} /> Batch upgrade</Link>
            <Link to="/clusters" className="btn-primary btn-sm"><ArrowUpCircle size={13} /> New upgrade</Link>
          </div>
        </div>

        <div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
          <StatTile label="Running" value={count('active')} sub={count('active') ? 'upgrades in flight' : 'nothing running'}
            icon={<Loader2 size={15} className={count('active') ? 'animate-spin' : ''} />} tone={count('active') ? 'warning' : 'default'} />
          <StatTile label="Awaiting approval" value={count('pending')} sub={count('pending') ? 'needs a reviewer' : 'queue is empty'}
            icon={<Clock size={15} />} tone={count('pending') ? 'warning' : 'default'} />
          <StatTile label="Success rate" value={successRate === null ? '—' : `${successRate}%`}
            sub={`${upgrades.filter(u => u.status === 'completed').length} completed · ${upgrades.filter(u => u.status === 'failed').length} failed`}
            icon={<CheckCircle2 size={15} />} tone={successRate === null ? 'default' : successRate >= 80 ? 'good' : 'critical'} />
          <StatTile label="Avg. duration" value={avg ? duration(new Date(0).toISOString(), new Date(avg).toISOString()) : '—'}
            sub="completed upgrades" icon={<Clock size={15} />} />
        </div>

        {pending.length > 0 && filter !== 'pending' && (
          <div className="rounded-2xl border border-amber-500/30 bg-amber-500/[0.05]">
            <div className="flex items-center justify-between px-5 py-3">
              <p className="flex items-center gap-2 text-sm font-medium text-amber-200"><Clock size={14} /> {pending.length} upgrade{pending.length > 1 ? 's' : ''} waiting for approval</p>
              <button className="text-xs text-amber-300 hover:underline" onClick={() => setFilter('pending')}>Show only these</button>
            </div>
            <div className="divide-y divide-amber-500/10 border-t border-amber-500/15">
              {pending.slice(0, 3).map(u => (
                <Link key={u.id} to={`/upgrades/${u.id}`} className="flex items-center gap-4 px-5 py-2.5 text-sm hover:bg-amber-500/[0.04]">
                  <span className="text-white">{u.cluster?.name}</span>
                  <span className="font-mono text-xs text-slate-400">{shortVersion(u.current_version)} → <span className="text-white">{shortVersion(u.target_version)}</span></span>
                  <span className="text-xs text-slate-500">by {u.created_by} · {relativeTime(u.created_at)}</span>
                  {u.preflight_status === 'fail' && <span className="text-xs text-red-300">pre-flight failed</span>}
                  <span className="ml-auto inline-flex items-center gap-1 text-xs text-amber-300">Review <ChevronRight size={12} /></span>
                </Link>
              ))}
            </div>
          </div>
        )}

        {/* Filters */}
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex overflow-hidden rounded-lg border border-[#1f2937] bg-[#0f1723] text-xs">
            {FILTERS.map(f => (
              <button key={f.id} onClick={() => setFilter(f.id)}
                className={`px-3 py-2 ${filter === f.id ? 'bg-white/10 text-white' : 'text-slate-400 hover:text-slate-200'}`}>
                {f.label} <span className="ml-1 tabular-nums text-slate-500">{count(f.id)}</span>
              </button>
            ))}
          </div>
          <select value={clusterID} onChange={e => { const v = e.target.value; v ? params.set('cluster_id', v) : params.delete('cluster_id'); setParams(params) }}
            className="h-9 rounded-lg border border-[#1f2937] bg-[#0f1723] px-3 text-xs text-slate-300 focus:outline-none">
            <option value="">All clusters</option>
            {clusters.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
          {clusterName && (
            <button onClick={() => { params.delete('cluster_id'); setParams(params) }}
              className="inline-flex items-center gap-1 rounded-md bg-white/5 px-2 py-1 text-xs text-slate-300 hover:bg-white/10">
              {clusterName} <X size={11} />
            </button>
          )}
          <div className="relative ml-auto">
            <Search size={13} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-slate-500" />
            <input value={q} onChange={e => setQ(e.target.value)} placeholder="Search cluster, version, user…"
              className="h-9 w-64 rounded-lg border border-[#1f2937] bg-[#0f1723] pl-8 pr-3 text-xs text-slate-200 placeholder-slate-600 focus:border-sky-500/50 focus:outline-none" />
          </div>
        </div>

        {/* Table */}
        <div className="overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723]">
          {isLoading ? (
            <div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
          ) : rows.length === 0 ? (
            <div className="py-16 text-center">
              <ArrowUpCircle size={28} className="mx-auto text-slate-700" />
              <p className="mt-3 text-sm text-slate-400">{upgrades.length ? 'No upgrades match these filters' : 'No upgrades yet'}</p>
              <p className="mt-1 text-xs text-slate-600">Start one from a cluster's Upgrade path tab</p>
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                    <th className="px-5 py-3 font-medium">Cluster</th>
                    <th className="px-3 py-3 font-medium">Version</th>
                    <th className="px-3 py-3 font-medium">Status</th>
                    <th className="w-44 px-3 py-3 font-medium">Progress</th>
                    <th className="px-3 py-3 font-medium">Method</th>
                    <th className="px-3 py-3 font-medium">Duration</th>
                    <th className="px-3 py-3 font-medium">Requested</th>
                    <th className="px-5 py-3" />
                  </tr>
                </thead>
                <tbody>
                  {rows.map(u => <Row key={u.id} u={u} onOpen={() => navigate(`/upgrades/${u.id}`)} />)}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>
    </Layout>
  )
}

function Row({ u, onOpen }: { u: UpgradeJob; onOpen: () => void }) {
  const st = JOB_STATUS[u.status] ?? JOB_STATUS.failed
  const nodes = parseProgress(u)
  const done = nodes.filter(n => n.phase === 'done' || n.phase === 'skipped').length
  const active = ['in_progress', 'rolling_back'].includes(u.status)
  const pctDone = nodes.length ? (done / nodes.length) * 100 : u.status === 'completed' ? 100 : 0
  return (
    <tr onClick={onOpen} className="group cursor-pointer border-b border-white/[0.04] last:border-0 hover:bg-white/[0.02]">
      <td className="px-5 py-3.5">
        <div className="flex items-center gap-2.5">
          <span className="font-medium text-white group-hover:text-sky-300">{u.cluster?.name ?? u.cluster_id.slice(0, 8)}</span>
          <DistroBadge distro={u.distro || u.cluster?.distro} />
        </div>
        <p className="mt-0.5 font-mono text-[11px] text-slate-600">#{u.id.slice(0, 8)}</p>
      </td>
      <td className="px-3 py-3.5 font-mono text-xs">
        <span className="text-slate-400">{shortVersion(u.current_version)}</span>
        <ArrowRight size={10} className="mx-1.5 inline text-slate-600" />
        <span className="text-white">{shortVersion(u.target_version)}</span>
      </td>
      <td className="px-3 py-3.5">
        <span className="inline-flex items-center gap-1.5 text-xs text-slate-200">
          <st.icon size={13} style={{ color: st.color }} className={u.status === 'in_progress' ? 'animate-spin' : ''} />
          {st.label}
        </span>
        {u.health_status === 'degraded' && u.status === 'completed' && (
          <p className="mt-0.5 inline-flex items-center gap-1 text-[11px] text-orange-300"><HeartPulse size={10} /> degraded after upgrade</p>
        )}
        {u.batch_id && <p className="mt-0.5 inline-flex items-center gap-1 text-[11px] text-slate-500"><Layers size={10} /> batch</p>}
        {u.status === 'failed' && u.error_message && (
          <p className="mt-0.5 max-w-[16rem] truncate text-[11px] text-red-300/70" title={u.error_message}>{u.error_message}</p>
        )}
      </td>
      <td className="px-3 py-3.5">
        {nodes.length || u.status === 'completed' ? (
          <div>
            <div className="h-1.5 rounded-full" style={{ background: TRACK }}>
              <div className={`h-full rounded-full ${active ? 'animate-pulse' : ''}`}
                style={{ width: `${pctDone}%`, background: u.status === 'failed' ? STATUS.critical : u.status === 'completed' ? STATUS.good : '#338ced' }} />
            </div>
            <p className="mt-1 text-[11px] tabular-nums text-slate-500">{nodes.length ? `${done}/${nodes.length} nodes` : 'done'}</p>
          </div>
        ) : <span className="text-xs text-slate-600">—</span>}
      </td>
      <td className="px-3 py-3.5">
        <p className="text-xs text-slate-300">{methodMeta(u.method || 'suc').label}</p>
        <p className="text-[11px] capitalize text-slate-500">{u.strategy}</p>
      </td>
      <td className="px-3 py-3.5 text-xs tabular-nums text-slate-400">{u.started_at ? duration(u.started_at, u.completed_at) : '—'}</td>
      <td className="px-3 py-3.5">
        <p className="text-xs text-slate-300">{u.created_by}</p>
        <p className="text-[11px] text-slate-500">{relativeTime(u.created_at)}</p>
      </td>
      <td className="px-5 py-3.5 text-right">
        <ChevronRight size={14} className="ml-auto text-slate-600 group-hover:text-slate-300" />
      </td>
    </tr>
  )
}
