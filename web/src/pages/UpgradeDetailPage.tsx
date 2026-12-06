import { Link, useParams } from 'react-router-dom'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { getUpgrade, approveUpgrade, cancelUpgrade, rollbackUpgrade, getUpgradeManifests, getUpgradeOptionDefaults } from '../api/client'
import { OptionsEditor } from '../components/OptionsEditor'
import { ALL_FIELDS, changedPaths, getPath, type Method } from '../components/upgradeOptionsSchema'
import { ChevronDown, SlidersHorizontal } from 'lucide-react'
import { Layout } from '../components/Layout'
import { LogViewer } from '../components/LogViewer'
import { DistroBadge, STATUS, TRACK } from '../components/viz'
import { methodMeta, shortVersion } from '../api/distro'
import type { HealthReport, NodeProgress, PreflightCheck, UpgradeJob } from '../api/types'
import {
  ArrowLeft, CheckCircle2, Circle, XCircle, Clock, ArrowRight, ThumbsUp, ThumbsDown,
  StopCircle, RotateCcw, Shield, Server, HardDrive, AlertTriangle, Loader2, MinusCircle,
  TerminalSquare, Wrench, User, HeartPulse, Layers,
} from 'lucide-react'

const ACTIVE = ['in_progress', 'approved', 'rolling_back']

export const JOB_STATUS: Record<string, { label: string; color: string; icon: typeof Circle }> = {
  pending_approval: { label: 'Awaiting approval', color: STATUS.warning, icon: Clock },
  approved:         { label: 'Approved · queued', color: '#338ced', icon: ThumbsUp },
  rejected:         { label: 'Rejected', color: STATUS.critical, icon: ThumbsDown },
  in_progress:      { label: 'In progress', color: '#338ced', icon: Loader2 },
  completed:        { label: 'Completed', color: STATUS.good, icon: CheckCircle2 },
  failed:           { label: 'Failed', color: STATUS.critical, icon: XCircle },
  rolling_back:     { label: 'Rolling back', color: STATUS.serious, icon: RotateCcw },
  rolled_back:      { label: 'Rolled back', color: STATUS.neutral, icon: RotateCcw },
}

const PHASE: Record<NodeProgress['phase'], { label: string; color: string }> = {
  pending:   { label: 'Pending',   color: STATUS.neutral },
  draining:  { label: 'Draining',  color: STATUS.warning },
  upgrading: { label: 'Upgrading', color: '#338ced' },
  verifying: { label: 'Verifying', color: '#338ced' },
  done:      { label: 'Upgraded',  color: STATUS.good },
  skipped:   { label: 'Already current', color: STATUS.good },
  failed:    { label: 'Failed',    color: STATUS.critical },
}

export function parseProgress(job?: UpgradeJob): NodeProgress[] {
  if (!job?.node_progress) return []
  try { return JSON.parse(job.node_progress) as NodeProgress[] } catch { return [] }
}

export function duration(from?: string, to?: string) {
  if (!from) return '—'
  const ms = (to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime()
  if (ms < 0) return '—'
  const s = Math.floor(ms / 1000)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${s % 60}s`
  return `${Math.floor(m / 60)}h ${m % 60}m`
}

export function UpgradeDetailPage() {
  const { id } = useParams<{ id: string }>()
  const qc = useQueryClient()
  const [comment, setComment] = useState('')
  const [, tick] = useState(0)

  const { data: job, isLoading } = useQuery({
    queryKey: ['upgrade', id],
    queryFn: () => getUpgrade(id!),
    refetchInterval: (q) => (q.state.data && ACTIVE.includes(q.state.data.status) ? 3_000 : 15_000),
  })

  const isActive = !!job && ACTIVE.includes(job.status)
  useEffect(() => {
    if (!isActive) return
    const t = setInterval(() => tick(x => x + 1), 1000)
    return () => clearInterval(t)
  }, [isActive])

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: ['upgrade', id] })
    qc.invalidateQueries({ queryKey: ['upgrades'] })
  }
  const approveMut = useMutation({ mutationFn: (a: 'approve' | 'reject') => approveUpgrade(id!, a, comment), onSuccess: invalidate })
  const cancelMut = useMutation({ mutationFn: () => cancelUpgrade(id!), onSuccess: invalidate })
  const rollbackMut = useMutation({ mutationFn: () => rollbackUpgrade(id!), onSuccess: invalidate })

  if (isLoading) return <Layout><div className="py-20 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div></Layout>
  if (!job) return <Layout><div className="py-20 text-center text-red-400">Upgrade not found</div></Layout>

  const st = JOB_STATUS[job.status] ?? JOB_STATUS.failed
  const mm = methodMeta(job.method || (job.current_version.includes('k3s') || job.current_version.includes('rke2') ? 'suc' : ''))
  const nodes = parseProgress(job)
  const doneNodes = nodes.filter(n => n.phase === 'done' || n.phase === 'skipped').length
  const canRollback = ['completed', 'failed'].includes(job.status) && (job.method === 'suc' || !job.method)
  let checks: PreflightCheck[] = []
  try { checks = JSON.parse(job.preflight_results) } catch { /* none */ }

  const stages = buildStages(job, nodes)

  return (
    <Layout>
      {/* ── Hero ── */}
      <div className="border-b border-[#1f2937] bg-gradient-to-b from-[#0b1622] to-transparent">
        <div className="mx-auto max-w-[1400px] px-8 py-5">
          <Link to="/upgrades" className="inline-flex items-center gap-1 text-xs text-slate-500 hover:text-slate-300">
            <ArrowLeft size={12} /> Upgrades
          </Link>
          <div className="mt-3 flex flex-wrap items-start justify-between gap-6">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2.5">
                <h1 className="text-2xl font-semibold tracking-tight text-white">
                  <Link to={`/clusters/${job.cluster_id}`} className="hover:text-sky-300">{job.cluster?.name ?? 'Cluster'}</Link>
                </h1>
                <DistroBadge distro={job.distro || job.cluster?.distro} size="md" />
                <span className="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium"
                  style={{ borderColor: `${st.color}55`, background: `${st.color}14`, color: '#e2e8f0' }}>
                  <st.icon size={12} style={{ color: st.color }} className={job.status === 'in_progress' ? 'animate-spin' : ''} />
                  {st.label}
                </span>
              </div>
              <div className="mt-3 flex items-center gap-3 font-mono text-lg">
                <span className="text-slate-400">{job.current_version}</span>
                <ArrowRight size={16} className="text-slate-600" />
                <span className="font-semibold text-white">{job.target_version}</span>
              </div>
              <div className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-slate-500">
                <span className="inline-flex items-center gap-1.5"><Wrench size={12} /> {mm.label}</span>
                <span className="inline-flex items-center gap-1.5 capitalize"><Server size={12} /> {job.strategy}</span>
                <span className="inline-flex items-center gap-1.5"><User size={12} /> {job.created_by}</span>
                {job.batch_id && (
                  <Link to={`/batches/${job.batch_id}`} className="inline-flex items-center gap-1.5 text-sky-400 hover:underline"><Layers size={12} /> part of a batch upgrade</Link>
                )}
                <span className="inline-flex items-center gap-1.5"><Clock size={12} />
                  {job.started_at ? `${isActive ? 'running' : 'took'} ${duration(job.started_at, job.completed_at)}` : `created ${new Date(job.created_at).toLocaleString()}`}
                </span>
              </div>
            </div>

            <div className="flex flex-wrap gap-2">
              {['in_progress', 'approved'].includes(job.status) && (
                <button className="btn-danger btn-sm admin-only" onClick={() => { if (confirm('Cancel this upgrade? Nodes already upgraded stay upgraded.')) cancelMut.mutate() }}>
                  <StopCircle size={13} /> Cancel
                </button>
              )}
              {canRollback && (
                <button className="btn-secondary btn-sm admin-only" onClick={() => { if (confirm(`Roll back to ${job.current_version}?`)) rollbackMut.mutate() }}>
                  <RotateCcw size={13} /> Roll back
                </button>
              )}
            </div>
          </div>

          {/* stages */}
          <div className="mt-6 grid grid-cols-2 gap-2 md:grid-cols-6">
            {stages.map((s, i) => (
              <div key={i} className="rounded-xl border bg-[#0b1320] px-3.5 py-3"
                style={{ borderColor: s.state === 'active' ? '#338ced66' : s.state === 'failed' ? `${STATUS.critical}66` : '#1f2937' }}>
                <div className="flex items-center gap-2">
                  {s.state === 'done' ? <CheckCircle2 size={14} style={{ color: STATUS.good }} />
                    : s.state === 'failed' ? <XCircle size={14} style={{ color: STATUS.critical }} />
                    : s.state === 'active' ? <Loader2 size={14} className="animate-spin text-sky-400" />
                    : s.state === 'skipped' ? <MinusCircle size={14} className="text-slate-600" />
                    : <Circle size={14} className="text-slate-600" />}
                  <span className={`text-xs font-medium ${s.state === 'pending' || s.state === 'skipped' ? 'text-slate-500' : 'text-slate-200'}`}>{s.label}</span>
                </div>
                <p className="mt-1 truncate pl-[22px] text-[11px] text-slate-500">{s.detail}</p>
              </div>
            ))}
          </div>

          {nodes.length > 0 && (
            <div className="mt-4">
              <div className="mb-1.5 flex justify-between text-[11px] text-slate-500">
                <span>Nodes upgraded</span>
                <span className="tabular-nums text-slate-300">{doneNodes}/{nodes.length}</span>
              </div>
              <div className="flex h-2 gap-[2px]">
                {nodes.map(n => (
                  <div key={n.name} title={`${n.name}: ${PHASE[n.phase]?.label}`}
                    className={`h-full flex-1 first:rounded-l-full last:rounded-r-full ${['draining', 'upgrading', 'verifying'].includes(n.phase) ? 'animate-pulse' : ''}`}
                    style={{ background: n.phase === 'pending' ? TRACK : PHASE[n.phase]?.color }} />
                ))}
              </div>
            </div>
          )}
        </div>
      </div>

      <div className="mx-auto max-w-[1400px] space-y-6 px-8 py-6">
        {job.error_message && (
          <div className="flex items-start gap-3 rounded-xl border border-red-900/60 bg-red-950/30 p-4 text-sm text-red-300">
            <AlertTriangle size={16} className="mt-0.5 flex-shrink-0" />
            <div><p className="font-medium">Upgrade failed</p><p className="mt-0.5 text-xs text-red-300/80">{job.error_message}</p></div>
          </div>
        )}

        <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-3">
          <div className="min-w-0 space-y-6 xl:col-span-2">
            {/* Node progress */}
            <Card title="Nodes" icon={<Server size={14} />} right={<span className="text-[11px] text-slate-500">{mm.maxHop === 1 ? 'control plane first, then workers' : 'SUC plans: servers → agents'}</span>}>
              {nodes.length === 0 ? (
                <p className="px-5 py-6 text-sm text-slate-500">
                  {job.status === 'pending_approval' ? 'Node progress appears once the upgrade is approved and starts.' : 'No per-node progress recorded for this job.'}
                </p>
              ) : (
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                      <th className="px-5 py-2.5 font-medium">Node</th>
                      <th className="px-3 py-2.5 font-medium">Version</th>
                      <th className="px-3 py-2.5 font-medium">State</th>
                      <th className="px-5 py-2.5 text-right font-medium">Time</th>
                    </tr>
                  </thead>
                  <tbody>
                    {nodes.map(n => {
                      const ph = PHASE[n.phase] ?? PHASE.pending
                      const busy = ['draining', 'upgrading', 'verifying'].includes(n.phase)
                      return (
                        <tr key={n.name} className="border-b border-white/[0.04] align-top last:border-0">
                          <td className="px-5 py-3">
                            <p className="font-mono text-xs text-white">{n.name}</p>
                            <p className="mt-0.5 inline-flex items-center gap-1 text-[11px] text-slate-500">
                              {n.role === 'control-plane' ? <Server size={10} /> : <HardDrive size={10} />} {n.role}
                            </p>
                          </td>
                          <td className="px-3 py-3 font-mono text-xs">
                            <span className={n.phase === 'done' || n.phase === 'skipped' ? 'text-white' : 'text-slate-400'}>{n.current || n.from}</span>
                            {n.phase !== 'done' && n.phase !== 'skipped' && (
                              <span className="text-slate-600"> → {shortVersion(n.to)}</span>
                            )}
                          </td>
                          <td className="px-3 py-3">
                            <span className="inline-flex items-center gap-1.5 text-xs text-slate-200">
                              <span className={`h-2 w-2 rounded-full ${busy ? 'animate-pulse' : ''}`} style={{ background: ph.color }} />
                              {ph.label}
                            </span>
                            {n.message && <p className="mt-1 max-w-md text-[11px] text-red-300/80">{n.message}</p>}
                          </td>
                          <td className="px-5 py-3 text-right text-xs tabular-nums text-slate-400">
                            {n.started_at ? duration(n.started_at, n.finished_at) : '—'}
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              )}
            </Card>

            <HealthCard job={job} />

            {/* Logs sit right under the nodes so the left column has no dead space */}
            <Card title="Logs" icon={<TerminalSquare size={14} />} padded>
              <LogViewer jobId={id!} isActive={isActive} height={nodes.length > 3 ? 460 : 600} />
            </Card>

            <JobSettings job={job} />
          </div>

          {/* Sidebar */}
          <div className="space-y-6 xl:sticky xl:top-6 xl:self-start">
            {job.status === 'pending_approval' && (
              <div className="rounded-2xl border border-amber-500/30 bg-amber-500/[0.05] p-5">
                <div className="flex items-center gap-2">
                  <Clock size={15} className="text-amber-400" />
                  <h3 className="text-sm font-semibold text-amber-200">Awaiting approval</h3>
                </div>
                <p className="mt-2 text-xs text-slate-400">
                  {mm.label} will upgrade <span className="text-white">{job.cluster?.name}</span> from{' '}
                  <span className="font-mono text-slate-300">{shortVersion(job.current_version)}</span> to{' '}
                  <span className="font-mono text-white">{shortVersion(job.target_version)}</span>.
                </p>
                {job.preflight_status === 'fail' && (
                  <p className="mt-3 flex items-center gap-1.5 rounded-lg border border-red-800/40 bg-red-950/40 p-2 text-xs text-red-300">
                    <AlertTriangle size={12} /> Pre-flight failed — review the checks below
                  </p>
                )}
                <textarea className="input mt-3 text-xs" rows={2} value={comment} onChange={e => setComment(e.target.value)} placeholder="Approval note (optional)" />
                <div className="mt-3 grid grid-cols-2 gap-2">
                  <button className="btn-success admin-only" onClick={() => approveMut.mutate('approve')} disabled={approveMut.isPending}><ThumbsUp size={13} /> Approve</button>
                  <button className="btn-danger admin-only" onClick={() => approveMut.mutate('reject')} disabled={approveMut.isPending}><ThumbsDown size={13} /> Reject</button>
                </div>
              </div>
            )}

            <Card title="Timeline" icon={<Clock size={14} />}>
              <ol className="relative space-y-4 px-5 py-4 before:absolute before:bottom-6 before:left-[26px] before:top-6 before:w-px before:bg-white/10">
                <TimelineItem color={STATUS.neutral} label="Created" who={job.created_by} at={job.created_at} />
                {job.approved_by && (
                  <TimelineItem color={job.status === 'rejected' ? STATUS.critical : STATUS.good}
                    label={job.status === 'rejected' ? 'Rejected' : 'Approved'} who={job.approved_by} at={job.approved_at ?? job.started_at ?? job.updated_at} note={job.approval_comment} />
                )}
                {job.started_at && <TimelineItem color="#338ced" label="Started" who="engine" at={job.started_at} />}
                {job.completed_at && (
                  <TimelineItem color={job.status === 'completed' ? STATUS.good : STATUS.critical}
                    label={job.status === 'completed' ? 'Completed' : job.status === 'rolled_back' ? 'Rolled back' : 'Failed'} who="engine" at={job.completed_at} />
                )}
              </ol>
            </Card>

            <Card title="Pre-flight" icon={<Shield size={14} />}
              right={<span className="text-[11px]" style={{ color: job.preflight_status === 'pass' ? STATUS.good : STATUS.critical }}>{job.preflight_status}</span>}>
              <div className="divide-y divide-white/[0.04]">
                {checks.map(c => (
                  <div key={c.name} className="flex items-start gap-2.5 px-5 py-2.5">
                    {c.status === 'pass' ? <CheckCircle2 size={13} className="mt-0.5 flex-shrink-0" style={{ color: STATUS.good }} />
                      : c.status === 'warn' ? <AlertTriangle size={13} className="mt-0.5 flex-shrink-0" style={{ color: STATUS.warning }} />
                      : <XCircle size={13} className="mt-0.5 flex-shrink-0" style={{ color: STATUS.critical }} />}
                    <div className="min-w-0">
                      <p className="text-xs text-slate-200">{c.name}</p>
                      <p className="text-[11px] leading-snug text-slate-500">{c.message}</p>
                    </div>
                  </div>
                ))}
                {checks.length === 0 && <p className="px-5 py-3 text-xs text-slate-500">No pre-flight results</p>}
              </div>
            </Card>
          </div>
        </div>

      </div>
    </Layout>
  )
}

type Stage = { label: string; detail: string; state: 'done' | 'active' | 'pending' | 'failed' | 'skipped' }

function buildStages(job: UpgradeJob, nodes: NodeProgress[]): Stage[] {
  const s = job.status
  const failed = s === 'failed'
  const cps = nodes.filter(n => n.role === 'control-plane')
  const wks = nodes.filter(n => n.role === 'worker')
  const finished = (n: NodeProgress) => n.phase === 'done' || n.phase === 'skipped'
  const groupState = (g: NodeProgress[], prevDone: boolean): Stage['state'] => {
    if (g.length === 0) return prevDone || s === 'completed' ? 'skipped' : 'pending'
    if (g.every(finished)) return 'done'
    if (g.some(n => n.phase === 'failed')) return 'failed'
    if (g.some(n => n.phase !== 'pending')) return 'active'
    if (failed) return 'pending'
    return s === 'in_progress' && prevDone ? 'active' : 'pending'
  }
  const started = ['in_progress', 'completed', 'failed', 'rolling_back', 'rolled_back'].includes(s)
  const cpState: Stage['state'] = started ? (nodes.length ? groupState(cps, true) : s === 'completed' ? 'done' : failed ? 'failed' : 'active') : 'pending'
  const wkState: Stage['state'] = started ? (nodes.length ? groupState(wks, cpState === 'done' || cpState === 'skipped') : s === 'completed' ? 'done' : 'pending') : 'pending'

  return [
    { label: 'Pre-flight', detail: job.preflight_status === 'pass' ? 'all checks passed' : 'issues found', state: job.preflight_status === 'pass' ? 'done' : 'failed' },
    {
      label: 'Approval',
      detail: s === 'pending_approval' ? 'waiting for approver' : s === 'rejected' ? `rejected by ${job.approved_by}` : job.approved_by ? `by ${job.approved_by}` : '—',
      state: s === 'pending_approval' ? 'active' : s === 'rejected' ? 'failed' : 'done',
    },
    { label: 'Control plane', detail: cps.length ? `${cps.filter(finished).length}/${cps.length} nodes` : 'servers', state: s === 'rejected' ? 'pending' : cpState },
    { label: 'Workers', detail: wks.length ? `${wks.filter(finished).length}/${wks.length} · ${job.strategy}` : nodes.length ? 'no worker nodes' : job.strategy, state: s === 'rejected' ? 'pending' : wkState },
    healthStage(job, wkState),
    {
      label: 'Complete', detail: s === 'completed' ? `in ${duration(job.started_at, job.completed_at)}` : failed ? 'stopped' : '—',
      state: s === 'completed' ? 'done' : failed ? 'failed' : 'pending',
    },
  ]
}

export function parseHealth(job?: UpgradeJob): HealthReport | null {
  if (!job?.health_report) return null
  try { return JSON.parse(job.health_report) as HealthReport } catch { return null }
}

function healthStage(job: UpgradeJob, wkState: Stage['state']): Stage {
  const h = job.health_status
  const rep = parseHealth(job)
  if (h === 'skipped') return { label: 'Health check', detail: 'skipped', state: 'skipped' }
  if (h === 'healthy') return { label: 'Health check', detail: 'nothing got worse', state: 'done' }
  if (h === 'degraded') return { label: 'Health check', detail: `${rep?.issues.length ?? 0} regression(s)`, state: 'failed' }
  if (h === 'checking') return { label: 'Health check', detail: rep?.issues.length ? `${rep.issues.length} recovering…` : 'verifying…', state: job.status === 'failed' ? 'failed' : 'active' }
  if (job.status === 'completed' && !h) return { label: 'Health check', detail: 'not run (older job)', state: 'skipped' }
  return { label: 'Health check', detail: 'after all nodes', state: wkState === 'done' && job.status === 'in_progress' ? 'active' : 'pending' }
}

const ISSUE_KIND: Record<string, string> = { node: 'Node', workload: 'Workload', pod: 'Pods' }

function HealthCard({ job }: { job: UpgradeJob }) {
  const rep = parseHealth(job)
  const h = job.health_status
  if (!h && !rep) return null
  if (h === 'skipped' && !rep) {
    return (
      <Card title="Post-upgrade health" icon={<HeartPulse size={14} />}>
        <p className="px-5 py-4 text-xs text-slate-500">Health validation was turned off for this upgrade (or the pre-upgrade snapshot could not be taken).</p>
      </Card>
    )
  }
  const color = h === 'healthy' ? STATUS.good : h === 'degraded' ? STATUS.critical : '#338ced'
  const label = h === 'healthy' ? 'Healthy' : h === 'degraded' ? 'Degraded' : 'Checking…'
  return (
    <Card title="Post-upgrade health" icon={<HeartPulse size={14} />}
      right={<span className="inline-flex items-center gap-1.5 text-xs font-medium" style={{ color }}>
        {h === 'checking' && <Loader2 size={12} className="animate-spin" />}{label}</span>}>
      {rep && (
        <div className="space-y-4 px-5 py-4">
          <p className="text-xs text-slate-300">{rep.message}</p>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
            <Mini label="Nodes ready" value={`${rep.nodes_ready}/${rep.nodes}`} ok={rep.nodes_ready === rep.nodes} />
            <Mini label="Workloads healthy" value={`${rep.workloads_healthy}/${rep.workloads_checked}`} ok={rep.workloads_healthy === rep.workloads_checked} />
            <Mini label="Regressions" value={String(rep.issues.length)} ok={rep.issues.length === 0} />
            <Mini label="Already broken before" value={String(rep.pre_existing.length)} ok={rep.pre_existing.length === 0} neutral />
          </div>
          {rep.issues.length > 0 && (
            <IssueList title={h === 'degraded' ? 'Broken by the upgrade' : 'Waiting to recover'} issues={rep.issues} color={h === 'degraded' ? STATUS.critical : STATUS.warning} />
          )}
          {rep.pre_existing.length > 0 && (
            <details className="text-xs">
              <summary className="cursor-pointer text-slate-500 hover:text-slate-300">{rep.pre_existing.length} problem(s) existed before the upgrade (ignored)</summary>
              <div className="mt-2"><IssueList issues={rep.pre_existing} color={STATUS.neutral} /></div>
            </details>
          )}
          <p className="text-[11px] text-slate-600">
            Snapshot {new Date(rep.before_at).toLocaleTimeString()} · last check {new Date(rep.checked_at).toLocaleTimeString()}
          </p>
        </div>
      )}
    </Card>
  )
}

function Mini({ label, value, ok, neutral }: { label: string; value: string; ok: boolean; neutral?: boolean }) {
  return (
    <div className="rounded-lg border border-white/5 bg-black/20 px-3 py-2">
      <p className="text-[10px] uppercase tracking-wider text-slate-500">{label}</p>
      <p className="mt-0.5 font-mono text-sm" style={{ color: ok ? '#e2e8f0' : neutral ? STATUS.warning : STATUS.critical }}>{value}</p>
    </div>
  )
}

function IssueList({ title, issues, color }: { title?: string; issues: { kind: string; object: string; message: string }[]; color: string }) {
  return (
    <div>
      {title && <p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider" style={{ color }}>{title}</p>}
      <div className="divide-y divide-white/[0.04] rounded-lg border border-white/5">
        {issues.slice(0, 50).map((i, n) => (
          <div key={n} className="flex items-center gap-3 px-3 py-1.5 text-xs">
            <span className="w-16 flex-shrink-0 text-[10px] uppercase tracking-wider text-slate-500">{ISSUE_KIND[i.kind] ?? i.kind}</span>
            <span className="min-w-0 flex-1 truncate font-mono text-slate-200" title={i.object}>{i.object}</span>
            <span className="flex-shrink-0 text-slate-400">{i.message}</span>
          </div>
        ))}
        {issues.length > 50 && <p className="px-3 py-1.5 text-[11px] text-slate-500">+{issues.length - 50} more</p>}
      </div>
    </div>
  )
}

function Card({ title, icon, right, children, padded = false }: { title: string; icon?: React.ReactNode; right?: React.ReactNode; children: React.ReactNode; padded?: boolean }) {
  return (
    <section className="rounded-2xl border border-[#1f2937] bg-[#0f1723]">
      <header className="flex items-center justify-between gap-3 border-b border-white/5 px-5 py-3.5">
        <h3 className="flex items-center gap-2 text-sm font-semibold text-slate-200"><span className="text-slate-500">{icon}</span>{title}</h3>
        {right}
      </header>
      <div className={padded ? 'p-4' : ''}>{children}</div>
    </section>
  )
}

function TimelineItem({ color, label, who, at, note }: { color: string; label: string; who: string; at: string; note?: string }) {
  return (
    <li className="relative flex gap-3 pl-0">
      <span className="relative z-10 mt-1 h-3 w-3 flex-shrink-0 rounded-full ring-4 ring-[#0f1723]" style={{ background: color }} />
      <div className="min-w-0 text-xs">
        <p className="text-slate-200">{label} <span className="text-slate-500">by {who}</span></p>
        <p className="text-[11px] text-slate-500">{new Date(at).toLocaleString()}</p>
        {note && <p className="mt-1 rounded-md bg-white/[0.03] px-2 py-1 text-[11px] italic text-slate-400">“{note}”</p>}
      </div>
    </li>
  )
}

// ── Settings the job ran with ────────────────────────────────────────────────

function JobSettings({ job }: { job: UpgradeJob }) {
  const [open, setOpen] = useState(false)
  const method = (job.method || 'suc') as Method
  const { data: man } = useQuery({ queryKey: ['job-manifests', job.id], queryFn: () => getUpgradeManifests(job.id), staleTime: Infinity })
  const { data: def } = useQuery({
    queryKey: ['upgrade-option-defaults', job.cluster_id, job.strategy],
    queryFn: () => getUpgradeOptionDefaults(job.cluster_id, job.strategy),
    staleTime: Infinity,
  })
  const opts = man?.options
  const defaults = def?.options
  const changed = opts && defaults ? changedPaths(opts, defaults, method) : []
  const show = (v: unknown) => (typeof v === 'boolean' ? (v ? 'on' : 'off') : Array.isArray(v) ? `${v.length} items` : typeof v === 'object' && v ? Object.entries(v).map(([k, x]) => `${k}=${x}`).join(',') || '—' : String(v ?? ''))
  return (
    <Card title="Upgrade settings" icon={<SlidersHorizontal size={14} />}
      right={
        <button onClick={() => setOpen(o => !o)} className="inline-flex items-center gap-1 text-xs text-slate-400 hover:text-white">
          {open ? 'Hide' : 'Show all · YAML · manifests'} <ChevronDown size={12} className={open ? 'rotate-180' : ''} />
        </button>
      }>
      <div className="px-5 py-4">
        {!opts || !defaults ? (
          <p className="text-xs text-slate-500">Loading…</p>
        ) : !open ? (
          changed.length === 0 ? (
            <p className="text-xs text-slate-400">This job ran with the default settings for {methodMeta(method).label} ({job.strategy}).</p>
          ) : (
            <div className="flex flex-wrap gap-2">
              {changed.map(p => {
                const f = ALL_FIELDS.find(x => x.path === p)!
                return (
                  <span key={p} className="rounded-md border border-sky-500/20 bg-sky-500/5 px-2 py-1 text-[11px]">
                    <span className="text-slate-400">{f.label}: </span>
                    <span className="font-mono text-sky-200">{show(getPath(opts, p))}</span>
                    <span className="text-slate-600"> (default {show(getPath(defaults, p))})</span>
                  </span>
                )
              })}
            </div>
          )
        ) : (
          <OptionsEditor method={method} value={opts} defaults={defaults} readOnly
            loadPreview={() => Promise.resolve(man!.yaml)} previewKey={['job', job.id]} />
        )}
      </div>
    </Card>
  )
}
