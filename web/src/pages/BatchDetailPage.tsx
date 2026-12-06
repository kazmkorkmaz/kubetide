import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { approveBatch, cancelBatch, continueBatch, getBatch } from '../api/client'
import { Layout } from '../components/Layout'
import { DistroBadge, STATUS, TRACK } from '../components/viz'
import { shortVersion } from '../api/distro'
import { duration, parseHealth, parseProgress } from './UpgradeDetailPage'
import { BatchBar, BatchStatusPill, ITEM_STATUS } from './BatchesPage'
import type { BatchItem, UpgradeBatch } from '../api/types'
import {
  AlertTriangle, ArrowLeft, ArrowRight, ChevronRight, Clock, HeartPulse, Loader2, PauseCircle, Play, StopCircle, ThumbsDown, ThumbsUp, User,
} from 'lucide-react'

const ACTIVE = ['running', 'paused', 'pending_approval']

export function BatchDetailPage() {
  const { id } = useParams<{ id: string }>()
  const qc = useQueryClient()
  const [comment, setComment] = useState('')
  const [err, setErr] = useState('')

  const { data: b, isLoading } = useQuery({
    queryKey: ['batch', id],
    queryFn: () => getBatch(id!),
    refetchInterval: q => (q.state.data && ACTIVE.includes(q.state.data.status) ? 3_000 : 15_000),
  })
  const done = () => { setErr(''); qc.invalidateQueries({ queryKey: ['batch', id] }); qc.invalidateQueries({ queryKey: ['batches'] }) }
  const onError = (e: any) => setErr(e.response?.data?.error ?? 'Request failed')
  const approve = useMutation({ mutationFn: (a: 'approve' | 'reject') => approveBatch(id!, a, comment), onSuccess: done, onError })
  const cont = useMutation({ mutationFn: () => continueBatch(id!), onSuccess: done, onError })
  const cancel = useMutation({ mutationFn: () => cancelBatch(id!), onSuccess: done, onError })

  if (isLoading) return <Layout><div className="py-20 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div></Layout>
  if (!b) return <Layout><div className="py-20 text-center text-red-400">Batch not found</div></Layout>

  const upgraded = b.items.filter(i => i.status === 'completed' || i.status === 'degraded').length
  const failed = b.items.filter(i => i.status === 'failed' || i.status === 'degraded').length
  const waveNo = (w: number) => b.waves.indexOf(w) + 1

  return (
    <Layout>
      <div className="border-b border-[#1f2937] bg-gradient-to-b from-[#0b1622] to-transparent">
        <div className="mx-auto max-w-[1400px] px-8 py-5">
          <Link to="/batches" className="inline-flex items-center gap-1 text-xs text-slate-500 hover:text-slate-300"><ArrowLeft size={12} /> Batch upgrades</Link>
          <div className="mt-3 flex flex-wrap items-start justify-between gap-6">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2.5">
                <h1 className="text-2xl font-semibold tracking-tight text-white">{b.name}</h1>
                <BatchStatusPill status={b.status} />
              </div>
              <div className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-slate-500">
                <span className="inline-flex items-center gap-1.5"><User size={12} /> {b.created_by}{b.approved_by && ` · approved by ${b.approved_by}`}</span>
                <span className="capitalize">{b.strategy}</span>
                <span>{b.wave_approval === 'manual' ? 'pauses before each wave' : 'waves continue automatically'}</span>
                <span>{b.stop_on_failure ? 'stops on failure' : 'continues past failures'}</span>
                {b.max_parallel > 0 && <span>max {b.max_parallel} cluster{b.max_parallel > 1 ? 's' : ''} at once</span>}
                <span className="inline-flex items-center gap-1.5"><Clock size={12} />
                  {b.started_at ? duration(b.started_at, b.completed_at) : `created ${new Date(b.created_at).toLocaleString()}`}
                </span>
              </div>
            </div>
            <div className="flex flex-wrap gap-2">
              {b.status === 'paused' && (
                <button className="btn-primary btn-sm admin-only" disabled={cont.isPending} onClick={() => cont.mutate()}>
                  <Play size={13} /> Start wave {waveNo(b.current_wave)}
                </button>
              )}
              {ACTIVE.includes(b.status) && (
                <button className="btn-danger btn-sm admin-only" disabled={cancel.isPending}
                  onClick={() => { if (confirm('Cancel this batch? Running upgrades are stopped (nodes already upgraded stay upgraded) and later waves are skipped.')) cancel.mutate() }}>
                  <StopCircle size={13} /> Cancel batch
                </button>
              )}
            </div>
          </div>

          <div className="mt-5">
            <div className="mb-1.5 flex justify-between text-[11px] text-slate-500">
              <span>Clusters upgraded</span>
              <span className="tabular-nums text-slate-300">{upgraded}/{b.items.length}{failed > 0 && <span className="text-red-300"> · {failed} with problems</span>}</span>
            </div>
            <BatchBar batch={b} />
          </div>
        </div>
      </div>

      <div className="mx-auto max-w-[1400px] space-y-6 px-8 py-6">
        {err && <Banner tone="critical" title="Action failed">{err}</Banner>}
        {b.error_message && b.status !== 'cancelled' && <Banner tone="critical" title="Batch stopped">{b.error_message}</Banner>}
        {b.status === 'paused' && (
          <Banner tone="warning" title={`Wave ${waveNo(b.current_wave) - 1} finished — waiting for you`} icon={<PauseCircle size={16} className="mt-0.5 flex-shrink-0" />}>
            Check the results below, then start wave {waveNo(b.current_wave)} ({b.items.filter(i => i.wave === b.current_wave).length} cluster(s)).
          </Banner>
        )}

        {b.status === 'pending_approval' && (
          <div className="rounded-2xl border border-amber-500/30 bg-amber-500/[0.05] p-5">
            <h3 className="flex items-center gap-2 text-sm font-semibold text-amber-200"><Clock size={15} className="text-amber-400" /> Awaiting approval</h3>
            <p className="mt-2 text-xs text-slate-400">
              Approving starts wave 1 right away. {b.wave_approval === 'manual' ? 'You will be asked again before each following wave.' : 'Following waves start automatically.'} Pre-flight checks run for each cluster just before it starts.
            </p>
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <input className="input max-w-md text-xs" value={comment} onChange={e => setComment(e.target.value)} placeholder="Approval note (optional)" />
              <button className="btn-success btn-sm admin-only" disabled={approve.isPending} onClick={() => approve.mutate('approve')}><ThumbsUp size={13} /> Approve & start</button>
              <button className="btn-danger btn-sm admin-only" disabled={approve.isPending} onClick={() => approve.mutate('reject')}><ThumbsDown size={13} /> Reject</button>
            </div>
          </div>
        )}

        <div className="space-y-4">
          {b.waves.map((w, i) => (
            <Wave key={w} batch={b} wave={w} index={i} items={b.items.filter(it => it.wave === w)} />
          ))}
        </div>
      </div>
    </Layout>
  )
}

function Wave({ batch, wave, index, items }: { batch: UpgradeBatch; wave: number; index: number; items: BatchItem[] }) {
  const active = ['running', 'paused'].includes(batch.status) && batch.current_wave === wave
  const allDone = items.every(i => !['waiting', 'running'].includes(i.status))
  const anyFail = items.some(i => i.status === 'failed' || i.status === 'degraded')
  const state = items.every(i => i.status === 'waiting' || i.status === 'skipped') && !(active && batch.status === 'running')
    ? (items.every(i => i.status === 'skipped') ? 'skipped' : 'pending')
    : !allDone ? 'running' : anyFail ? 'problems' : 'done'
  const color = { pending: STATUS.neutral, skipped: STATUS.neutral, running: '#338ced', problems: STATUS.critical, done: STATUS.good }[state]
  const label = { pending: active ? 'next — waiting for your OK' : 'pending', skipped: 'skipped', running: 'in progress', problems: 'finished with problems', done: 'done' }[state]

  return (
    <section className="rounded-2xl border bg-[#0f1723]" style={{ borderColor: active && batch.status === 'running' ? '#338ced55' : '#1f2937' }}>
      <header className="flex items-center justify-between gap-3 border-b border-white/5 px-5 py-3">
        <h3 className="flex items-center gap-2.5 text-sm font-semibold text-slate-200">
          <span className="flex h-6 w-6 items-center justify-center rounded-md text-xs" style={{ background: `${color}22`, color }}>{index + 1}</span>
          Wave {index + 1}
          <span className="text-xs font-normal text-slate-500">{items.length} cluster{items.length > 1 ? 's' : ''} in parallel</span>
        </h3>
        <span className="inline-flex items-center gap-1.5 text-xs" style={{ color }}>
          {state === 'running' && <Loader2 size={12} className="animate-spin" />}{label}
        </span>
      </header>
      <table className="w-full text-sm">
        <tbody>
          {items.map(it => <ItemRow key={it.id} it={it} />)}
        </tbody>
      </table>
    </section>
  )
}

function ItemRow({ it }: { it: BatchItem }) {
  const navigate = useNavigate()
  const st = ITEM_STATUS[it.status]
  const job = it.job
  const nodes = parseProgress(job)
  const doneNodes = nodes.filter(n => n.phase === 'done' || n.phase === 'skipped').length
  const health = parseHealth(job)
  const hs = job?.health_status
  const row = (
    <>
      <td className="px-5 py-3">
        <div className="flex items-center gap-2">
          <span className="font-medium text-white group-hover:text-sky-300">{it.cluster?.name ?? it.cluster_id.slice(0, 8)}</span>
          <DistroBadge distro={it.cluster?.distro} />
        </div>
      </td>
      <td className="px-3 py-3 font-mono text-xs">
        <span className="text-slate-400">{shortVersion(it.current_version)}</span>
        <ArrowRight size={10} className="mx-1.5 inline text-slate-600" />
        <span className="text-white">{shortVersion(it.target_version)}</span>
      </td>
      <td className="px-3 py-3">
        <span className="inline-flex items-center gap-1.5 text-xs text-slate-200">
          <st.icon size={13} style={{ color: st.color }} className={it.status === 'running' ? 'animate-spin' : ''} />
          {it.status === 'running' && job ? (job.status === 'approved' ? 'Queued' : hs === 'checking' ? 'Checking health' : 'Upgrading') : st.label}
        </span>
        {it.message && <p className="mt-0.5 max-w-md text-[11px] text-slate-500" title={it.message}>{it.message}</p>}
      </td>
      <td className="w-44 px-3 py-3">
        {nodes.length > 0 ? (
          <div>
            <div className="flex h-1.5 gap-[2px]">
              {nodes.map(n => (
                <div key={n.name} title={`${n.name}: ${n.phase}`} className="h-full flex-1 first:rounded-l-full last:rounded-r-full"
                  style={{ background: n.phase === 'done' || n.phase === 'skipped' ? STATUS.good : n.phase === 'failed' ? STATUS.critical : n.phase === 'pending' ? TRACK : '#338ced' }} />
              ))}
            </div>
            <p className="mt-1 text-[11px] tabular-nums text-slate-500">{doneNodes}/{nodes.length} nodes</p>
          </div>
        ) : <span className="text-xs text-slate-600">—</span>}
      </td>
      <td className="px-3 py-3">
        {hs && hs !== 'skipped' ? (
          <span className="inline-flex items-center gap-1.5 text-xs"
            style={{ color: hs === 'healthy' ? STATUS.good : hs === 'degraded' ? STATUS.critical : '#7dd3fc' }}>
            <HeartPulse size={12} />
            {hs === 'healthy' ? 'healthy' : hs === 'degraded' ? `${health?.issues.length ?? 0} regression(s)` : health?.issues.length ? `${health.issues.length} recovering` : 'checking'}
          </span>
        ) : <span className="text-xs text-slate-600">{hs === 'skipped' ? 'not checked' : '—'}</span>}
      </td>
      <td className="px-5 py-3 text-right">
        {job && <ChevronRight size={14} className="ml-auto text-slate-600 group-hover:text-slate-300" />}
      </td>
    </>
  )
  return job ? (
    <tr className="group cursor-pointer border-b border-white/[0.04] last:border-0 hover:bg-white/[0.02]" onClick={() => navigate(`/upgrades/${job.id}`)}>{row}</tr>
  ) : (
    <tr className="border-b border-white/[0.04] last:border-0">{row}</tr>
  )
}

function Banner({ tone, title, children, icon }: { tone: 'critical' | 'warning'; title: string; children: React.ReactNode; icon?: React.ReactNode }) {
  const cls = tone === 'critical' ? 'border-red-900/60 bg-red-950/30 text-red-300' : 'border-amber-500/30 bg-amber-500/[0.06] text-amber-200'
  return (
    <div className={`flex items-start gap-3 rounded-xl border p-4 text-sm ${cls}`}>
      {icon ?? <AlertTriangle size={16} className="mt-0.5 flex-shrink-0" />}
      <div><p className="font-medium">{title}</p><p className="mt-0.5 text-xs opacity-80">{children}</p></div>
    </div>
  )
}

