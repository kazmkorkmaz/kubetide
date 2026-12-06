import { Link, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { getBatches } from '../api/client'
import { Layout } from '../components/Layout'
import { STATUS, TRACK, relativeTime } from '../components/viz'
import { duration } from './UpgradeDetailPage'
import type { BatchItemStatus, BatchStatus, UpgradeBatch } from '../api/types'
import {
  CheckCircle2, ChevronRight, Circle, Clock, Layers, Loader2, MinusCircle, PauseCircle, Plus, ThumbsDown, XCircle, AlertTriangle,
} from 'lucide-react'

export const BATCH_STATUS: Record<BatchStatus, { label: string; color: string; icon: typeof Circle }> = {
  pending_approval: { label: 'Awaiting approval', color: STATUS.warning, icon: Clock },
  rejected:         { label: 'Rejected', color: STATUS.critical, icon: ThumbsDown },
  running:          { label: 'Running', color: '#338ced', icon: Loader2 },
  paused:           { label: 'Waiting for next wave', color: STATUS.warning, icon: PauseCircle },
  completed:        { label: 'Completed', color: STATUS.good, icon: CheckCircle2 },
  failed:           { label: 'Failed', color: STATUS.critical, icon: XCircle },
  cancelled:        { label: 'Cancelled', color: STATUS.neutral, icon: MinusCircle },
}

export const ITEM_STATUS: Record<BatchItemStatus, { label: string; color: string; icon: typeof Circle }> = {
  waiting:   { label: 'Waiting', color: STATUS.neutral, icon: Circle },
  running:   { label: 'Upgrading', color: '#338ced', icon: Loader2 },
  completed: { label: 'Upgraded', color: STATUS.good, icon: CheckCircle2 },
  degraded:  { label: 'Upgraded · degraded', color: STATUS.serious, icon: AlertTriangle },
  failed:    { label: 'Failed', color: STATUS.critical, icon: XCircle },
  skipped:   { label: 'Skipped', color: STATUS.neutral, icon: MinusCircle },
}

export function BatchStatusPill({ status }: { status: BatchStatus }) {
  const st = BATCH_STATUS[status] ?? BATCH_STATUS.failed
  return (
    <span className="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium"
      style={{ borderColor: `${st.color}55`, background: `${st.color}14`, color: '#e2e8f0' }}>
      <st.icon size={12} style={{ color: st.color }} className={status === 'running' ? 'animate-spin' : ''} />
      {st.label}
    </span>
  )
}

/** Stacked bar: one segment per cluster, coloured by its state. */
export function BatchBar({ batch }: { batch: UpgradeBatch }) {
  return (
    <div className="flex h-2 gap-[2px]">
      {batch.items.map(it => {
        const st = ITEM_STATUS[it.status]
        return (
          <div key={it.id} title={`${it.cluster?.name}: ${st.label}`}
            className={`h-full flex-1 first:rounded-l-full last:rounded-r-full ${it.status === 'running' ? 'animate-pulse' : ''}`}
            style={{ background: it.status === 'waiting' ? TRACK : st.color }} />
        )
      })}
    </div>
  )
}

export function BatchesPage() {
  const navigate = useNavigate()
  const { data: batches = [], isLoading } = useQuery({ queryKey: ['batches'], queryFn: getBatches, refetchInterval: 5_000 })

  return (
    <Layout>
      <div className="mx-auto max-w-[1400px] space-y-6 p-8">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight text-white">Batch upgrades</h1>
            <p className="mt-1 text-sm text-slate-500">Upgrade many clusters in waves — e.g. dev first, then staging, then production</p>
          </div>
          <Link to="/batches/new" className="btn-primary btn-sm admin-only"><Plus size={13} /> New batch</Link>
        </div>

        <div className="overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723]">
          {isLoading ? (
            <div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
          ) : batches.length === 0 ? (
            <div className="py-16 text-center">
              <Layers size={28} className="mx-auto text-slate-700" />
              <p className="mt-3 text-sm text-slate-400">No batch upgrades yet</p>
              <p className="mt-1 text-xs text-slate-600">Group clusters into waves and roll a version out across the fleet</p>
              <Link to="/batches/new" className="btn-primary btn-sm mt-4 inline-flex admin-only"><Plus size={13} /> New batch</Link>
            </div>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                  <th className="px-5 py-3 font-medium">Batch</th>
                  <th className="px-3 py-3 font-medium">Status</th>
                  <th className="w-56 px-3 py-3 font-medium">Clusters</th>
                  <th className="px-3 py-3 font-medium">Waves</th>
                  <th className="px-3 py-3 font-medium">Duration</th>
                  <th className="px-3 py-3 font-medium">Requested</th>
                  <th className="px-5 py-3" />
                </tr>
              </thead>
              <tbody>
                {batches.map(b => {
                  const done = b.items.filter(i => ['completed', 'degraded'].includes(i.status)).length
                  const waveIdx = b.waves.indexOf(b.current_wave)
                  return (
                    <tr key={b.id} onClick={() => navigate(`/batches/${b.id}`)}
                      className="group cursor-pointer border-b border-white/[0.04] last:border-0 hover:bg-white/[0.02]">
                      <td className="px-5 py-3.5">
                        <p className="font-medium text-white group-hover:text-sky-300">{b.name}</p>
                        <p className="mt-0.5 text-[11px] capitalize text-slate-500">{b.strategy} · {b.wave_approval === 'manual' ? 'manual wave approval' : 'auto-advance'}{b.stop_on_failure ? ' · stop on failure' : ''}</p>
                      </td>
                      <td className="px-3 py-3.5">
                        <BatchStatusPill status={b.status} />
                        {b.error_message && <p className="mt-1 max-w-[18rem] truncate text-[11px] text-red-300/70" title={b.error_message}>{b.error_message}</p>}
                      </td>
                      <td className="px-3 py-3.5">
                        <BatchBar batch={b} />
                        <p className="mt-1 text-[11px] tabular-nums text-slate-500">{done}/{b.items.length} upgraded</p>
                      </td>
                      <td className="px-3 py-3.5 text-xs tabular-nums text-slate-300">
                        {['running', 'paused'].includes(b.status) && waveIdx >= 0 ? `wave ${waveIdx + 1} of ${b.waves.length}` : `${b.waves.length} wave${b.waves.length > 1 ? 's' : ''}`}
                      </td>
                      <td className="px-3 py-3.5 text-xs tabular-nums text-slate-400">{b.started_at ? duration(b.started_at, b.completed_at) : '—'}</td>
                      <td className="px-3 py-3.5">
                        <p className="text-xs text-slate-300">{b.created_by}</p>
                        <p className="text-[11px] text-slate-500">{relativeTime(b.created_at)}</p>
                      </td>
                      <td className="px-5 py-3.5 text-right"><ChevronRight size={14} className="ml-auto text-slate-600 group-hover:text-slate-300" /></td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </Layout>
  )
}
