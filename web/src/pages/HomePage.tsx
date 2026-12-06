import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { getClusters, getUpgrades } from '../api/client'
import { Layout } from '../components/Layout'
import {
  Server, ArrowUpCircle, Clock, Activity, ArrowRight, ChevronRight,
  Boxes, AlertTriangle, CheckCircle2, WifiOff, Layers, Cpu, RefreshCw,
} from 'lucide-react'
import type { Cluster, ClusterStats, UpgradeJob, PodPhaseCounts } from '../api/types'
import { shortVersion } from '../api/distro'
import {
  DistroBadge, DistroMix, Meter, PodPhaseBar, StatTile, VersionDrift,
  ConnDot, fmtBytes, fmtCPU, relativeTime, STATUS,
} from '../components/viz'

const UPGRADE_STATUS: Record<string, { label: string; color: string }> = {
  pending_approval: { label: 'Pending approval', color: STATUS.warning },
  approved:         { label: 'Approved',         color: '#338ced' },
  rejected:         { label: 'Rejected',         color: STATUS.critical },
  in_progress:      { label: 'In progress',      color: '#338ced' },
  completed:        { label: 'Completed',        color: STATUS.good },
  failed:           { label: 'Failed',           color: STATUS.critical },
  rolling_back:     { label: 'Rolling back',     color: STATUS.serious },
  rolled_back:      { label: 'Rolled back',      color: STATUS.neutral },
}

export function HomePage() {
  const { data: clusters = [], isLoading, isFetching, refetch } = useQuery<Cluster[]>({
    queryKey: ['clusters'],
    queryFn: getClusters,
    refetchInterval: 30_000,
  })

  const { data: upgrades = [] } = useQuery<UpgradeJob[]>({
    queryKey: ['upgrades'],
    queryFn: () => getUpgrades(),
    refetchInterval: 10_000,
  })

  // Pods, capacity, events and failing pods come with the cluster list (the inventory's
  // stats tier, refreshed every few minutes in the background) — one request for the whole
  // fleet instead of one per cluster.
  const connectedClusters = clusters.filter(c => c.status === 'connected')
  const infoById = new Map<string, ClusterStats>()
  for (const c of connectedClusters) if (c.stats) infoById.set(c.id, c.stats)
  const infos = [...infoById.values()]
  const staleClusters = clusters.filter(c => c.stale && c.status === 'connected')

  // ── fleet aggregates ──
  const connected = connectedClusters.length
  const totalNodes = clusters.reduce((s, c) => s + (c.node_count || 0), 0)
  const readyNodes = clusters.reduce((s, c) => s + (c.ready_count || 0), 0)
  const behindClusters = clusters.filter(c => c.versions_behind > 0)
  const pending = upgrades.filter(u => u.status === 'pending_approval').length
  const inProgress = upgrades.filter(u => u.status === 'in_progress' || u.status === 'rolling_back').length

  const pods: PodPhaseCounts = { running: 0, pending: 0, succeeded: 0, failed: 0, unknown: 0 }
  const res = { cpuAlloc: 0, cpuReq: 0, cpuUse: 0, memAlloc: 0, memReq: 0, memUse: 0, metricsClusters: 0 }
  for (const i of infos) {
    for (const k of Object.keys(pods) as (keyof PodPhaseCounts)[]) pods[k] += i.pods?.[k] ?? 0
    res.cpuAlloc += i.resources.cpu_allocatable
    res.cpuReq += i.resources.cpu_requests
    res.memAlloc += i.resources.memory_allocatable
    res.memReq += i.resources.memory_requests
    if (i.metrics_available) {
      res.cpuUse += i.resources.cpu_usage
      res.memUse += i.resources.memory_usage
      res.metricsClusters++
    }
  }
  const allMetrics = infos.length > 0 && res.metricsClusters === infos.length
  const totalPods = Object.values(pods).reduce((a, b) => a + b, 0)

  // ── attention items ──
  type Issue = { cluster: Cluster; kind: 'pod' | 'event' | 'node' | 'conn'; title: string; detail: string; when?: string }
  const issues: Issue[] = []
  for (const c of clusters) {
    if (c.status !== 'connected') {
      issues.push({ cluster: c, kind: 'conn', title: 'Cluster unreachable', detail: c.status_message || c.api_endpoint })
      continue
    }
    for (const n of c.not_ready_nodes ?? []) {
      issues.push({ cluster: c, kind: 'node', title: `Node ${n} not ready`, detail: c.name })
    }
    const i = infoById.get(c.id)
    if (!i) continue
    for (const p of i.problem_pods ?? []) {
      issues.push({ cluster: c, kind: 'pod', title: `${p.reason}`, detail: `${p.namespace}/${p.name}${p.restarts ? ` · ${p.restarts} restarts` : ''}` })
    }
  }
  const events = infos.length
    ? connectedClusters.flatMap(c => (infoById.get(c.id)?.events ?? []).map(e => ({ c, e })))
        .sort((a, b) => new Date(b.e.last_seen).getTime() - new Date(a.e.last_seen).getTime())
        .slice(0, 6)
    : []

  const recentUpgrades = [...upgrades]
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    .slice(0, 6)

  const loadingInfo = isLoading || (connectedClusters.length > 0 && infos.length === 0)

  return (
    <Layout>
      <div className="mx-auto max-w-[1400px] space-y-6 p-8">

        {/* Header */}
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight text-white">Fleet overview</h1>
            <p className="mt-1 text-sm text-slate-500">
              {isLoading ? 'Loading clusters…' : `${clusters.length} clusters · ${totalNodes} nodes · ${totalPods || '—'} pods`}
              {staleClusters.length > 0 && <span className="ml-2 text-amber-400">· {staleClusters.length} showing last known state</span>}
            </p>
          </div>
          <div className="flex gap-2">
            <button className="btn-secondary btn-sm" onClick={() => refetch()} title="Refresh">
              <RefreshCw size={13} className={isFetching ? 'animate-spin' : ''} />
            </button>
            <Link to="/clusters" className="btn-secondary btn-sm"><Server size={13} /> Clusters</Link>
            <Link to="/upgrades" className="btn-primary btn-sm"><ArrowUpCircle size={13} /> Upgrades</Link>
          </div>
        </div>

        {/* KPI row */}
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <StatTile
            label="Clusters"
            value={<>{connected}<span className="text-lg text-slate-500">/{clusters.length}</span></>}
            sub={connected === clusters.length ? 'All reachable' : `${clusters.length - connected} unreachable`}
            icon={<Layers size={15} />}
            tone={connected === clusters.length ? 'good' : 'critical'}
          >
            <DistroMix clusters={clusters} />
          </StatTile>

          <StatTile
            label="Nodes ready"
            value={<>{readyNodes}<span className="text-lg text-slate-500">/{totalNodes}</span></>}
            sub={readyNodes === totalNodes ? 'All nodes Ready' : `${totalNodes - readyNodes} not ready`}
            icon={<Server size={15} />}
            tone={readyNodes === totalNodes ? 'good' : 'warning'}
          >
            <div className="flex h-2.5 gap-[2px]">
              {clusters.flatMap(c => Array.from({ length: c.node_count || 0 }, (_, i) => (
                <div key={`${c.id}-${i}`} className="h-full flex-1 first:rounded-l-full last:rounded-r-full"
                  title={`${c.name}`}
                  style={{ background: i < (c.ready_count || 0) ? STATUS.good : STATUS.critical }} />
              )))}
            </div>
            <p className="mt-2.5 text-xs text-slate-500">one segment per node</p>
          </StatTile>

          <StatTile
            label="Pods"
            value={totalPods || (loadingInfo ? '…' : '—')}
            sub={pods.pending + pods.failed > 0 ? `${pods.pending + pods.failed} need attention` : 'All pods healthy'}
            icon={<Boxes size={15} />}
            tone={pods.failed > 0 ? 'critical' : pods.pending > 0 ? 'warning' : 'good'}
          >
            <PodPhaseBar pods={pods} />
          </StatTile>

          <StatTile
            label="Version drift"
            value={<>{behindClusters.length}<span className="text-lg text-slate-500">/{clusters.length}</span></>}
            sub={behindClusters.length ? 'clusters behind their distro stable' : 'Every cluster is current'}
            icon={<ArrowUpCircle size={15} />}
            tone={behindClusters.some(c => c.versions_behind >= 3) ? 'critical' : behindClusters.length ? 'warning' : 'good'}
          >
            <div className="flex items-center gap-4 text-xs">
              <span className="inline-flex items-center gap-1.5 text-slate-400"><Clock size={12} /> {pending} awaiting approval</span>
              <span className="inline-flex items-center gap-1.5 text-slate-400"><Activity size={12} className={inProgress ? 'animate-pulse text-sky-400' : ''} /> {inProgress} running</span>
            </div>
          </StatTile>
        </div>

        {/* Capacity + drift */}
        <div className="grid grid-cols-1 gap-4 xl:grid-cols-5">
          <Panel title="Fleet capacity" icon={<Cpu size={14} />} className="xl:col-span-2"
            right={<span className="text-[11px] text-slate-500">{allMetrics ? 'live · metrics-server' : res.metricsClusters ? `live on ${res.metricsClusters}/${infos.length} clusters` : 'requests only'}</span>}>
            {infos.length === 0 ? (
              <p className="py-8 text-center text-sm text-slate-500">{loadingInfo ? 'Collecting metrics…' : 'No connected clusters'}</p>
            ) : (
              <div className="space-y-5">
                <Meter label="CPU" usage={res.metricsClusters ? res.cpuUse : -1} requests={res.cpuReq} total={res.cpuAlloc} format={fmtCPU} />
                <Meter label="Memory" usage={res.metricsClusters ? res.memUse : -1} requests={res.memReq} total={res.memAlloc} format={fmtBytes} />
                <div className="grid grid-cols-3 gap-3 border-t border-white/5 pt-4 text-center">
                  <MiniStat label="Allocatable CPU" value={fmtCPU(res.cpuAlloc)} />
                  <MiniStat label="Allocatable RAM" value={fmtBytes(res.memAlloc)} />
                  <MiniStat label="Pod slots" value={`${totalPods}/${infos.reduce((s, i) => s + (i.resources.pod_capacity ?? 0), 0)}`} />
                </div>
                <div className="border-t border-white/5 pt-4">
                  <p className="mb-3 text-[11px] uppercase tracking-wider text-slate-500">Busiest clusters · memory</p>
                  <div className="space-y-3">
                    {connectedClusters
                      .map(c => ({ c, i: infoById.get(c.id) }))
                      .filter((x): x is { c: Cluster; i: ClusterStats } => !!x.i)
                      .sort((a, b) => memShare(b.i) - memShare(a.i))
                      .slice(0, 4)
                      .map(({ c, i }) => (
                        <Link key={c.id} to={`/clusters/${c.id}`} className="block">
                          <Meter compact label={c.name} usage={i.resources.memory_usage} requests={i.resources.memory_requests}
                            total={i.resources.memory_allocatable} format={fmtBytes} />
                        </Link>
                      ))}
                  </div>
                </div>
                <p className="text-[11px] leading-relaxed text-slate-500">
                  Bar = live usage, white tick = scheduled requests. Colors turn amber at 70%, orange at 85%, red at 95%.
                </p>
              </div>
            )}
          </Panel>

          <Panel title="Version drift" icon={<ArrowUpCircle size={14} />} className="xl:col-span-3"
            right={<span className="text-[11px] text-slate-500">compared with each distro's latest stable release</span>}>
            <VersionDrift clusters={clusters} />
          </Panel>
        </div>

        {/* Fleet table */}
        <Panel title="Clusters" icon={<Layers size={14} />} padded={false}
          right={<Link to="/clusters" className="inline-flex items-center gap-1 text-xs text-sky-400 hover:text-sky-300">Manage <ChevronRight size={12} /></Link>}>
          {clusters.length === 0 ? (
            <div className="p-10 text-center">
              <p className="text-sm text-slate-400">No clusters registered</p>
              <Link to="/clusters" className="btn-secondary btn-sm mt-4">Add a cluster</Link>
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                    <th className="px-5 py-3 font-medium">Cluster</th>
                    <th className="px-3 py-3 font-medium">Distro</th>
                    <th className="px-3 py-3 font-medium">Version</th>
                    <th className="px-3 py-3 font-medium">Nodes</th>
                    <th className="px-3 py-3 font-medium">Pods</th>
                    <th className="w-40 px-3 py-3 font-medium">CPU</th>
                    <th className="w-40 px-3 py-3 font-medium">Memory</th>
                    <th className="px-5 py-3" />
                  </tr>
                </thead>
                <tbody>
                  {[...clusters].sort((a, b) => a.name.localeCompare(b.name)).map(c => {
                    const i = infoById.get(c.id)
                    const problems = (i?.problem_pods?.length ?? 0)
                    return (
                      <tr key={c.id} className="group border-b border-white/[0.04] last:border-0 hover:bg-white/[0.02]">
                        <td className="px-5 py-3.5">
                          <Link to={`/clusters/${c.id}`} className="flex items-center gap-3">
                            <ConnDot status={c.status} />
                            <div className="min-w-0">
                              <p className="truncate font-medium text-white group-hover:text-sky-300">{c.name}</p>
                              <p className="truncate font-mono text-[11px] text-slate-500">
                                {c.mode === 'agent' ? 'via agent' : c.api_endpoint.replace(/^https?:\/\//, '')}
                                {c.stale && c.status === 'connected' && <span className="ml-1.5 text-amber-400">· stale</span>}
                              </p>
                            </div>
                          </Link>
                        </td>
                        <td className="px-3 py-3.5"><DistroBadge distro={c.distro} /></td>
                        <td className="px-3 py-3.5">
                          <p className="font-mono text-xs text-slate-200">{c.current_version || '—'}</p>
                          {c.current_version && (
                            c.versions_behind > 0
                              ? <p className={`mt-0.5 text-[11px] ${c.versions_behind >= 3 ? 'text-red-400' : 'text-amber-400'}`}>
                                  {c.versions_behind} behind · {shortVersion(c.latest_stable)}
                                </p>
                              : <p className="mt-0.5 text-[11px] text-emerald-400">current</p>
                          )}
                        </td>
                        <td className="px-3 py-3.5 tabular-nums text-slate-300">
                          {c.status === 'connected' ? <>{c.ready_count}<span className="text-slate-500">/{c.node_count}</span></> : '—'}
                        </td>
                        <td className="px-3 py-3.5 tabular-nums text-slate-300">
                          {c.status === 'connected' ? c.pod_count : '—'}
                          {problems > 0 && <span className="ml-2 inline-flex items-center gap-1 text-[11px] text-amber-400"><AlertTriangle size={11} />{problems}</span>}
                        </td>
                        <td className="px-3 py-3.5">
                          {i ? <Meter compact label={i.metrics_available ? 'used' : 'requested'} usage={i.resources.cpu_usage} requests={i.resources.cpu_requests} total={i.resources.cpu_allocatable} format={fmtCPU} />
                             : <span className="text-xs text-slate-600">—</span>}
                        </td>
                        <td className="px-3 py-3.5">
                          {i ? <Meter compact label={i.metrics_available ? 'used' : 'requested'} usage={i.resources.memory_usage} requests={i.resources.memory_requests} total={i.resources.memory_allocatable} format={fmtBytes} />
                             : <span className="text-xs text-slate-600">—</span>}
                        </td>
                        <td className="px-5 py-3.5 text-right">
                          <Link to={`/clusters/${c.id}`} className="text-slate-600 group-hover:text-slate-300"><ChevronRight size={15} /></Link>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Panel>

        {/* Attention + upgrades */}
        <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
          <Panel title="Needs attention" icon={<AlertTriangle size={14} />} padded={false}
            right={<span className="text-[11px] text-slate-500">{issues.length} issue{issues.length !== 1 ? 's' : ''}</span>}>
            {issues.length === 0 && events.length === 0 ? (
              <div className="flex items-center gap-3 px-5 py-8 text-sm text-slate-400">
                <CheckCircle2 size={18} className="text-emerald-400" /> Nothing needs attention across the fleet.
              </div>
            ) : (
              <div className="divide-y divide-white/[0.04]">
                {issues.slice(0, 8).map((it, idx) => (
                  <Link key={idx} to={`/clusters/${it.cluster.id}`} className="flex items-start gap-3 px-5 py-3 hover:bg-white/[0.02]">
                    {it.kind === 'conn' ? <WifiOff size={14} className="mt-0.5 text-red-400" /> : <AlertTriangle size={14} className="mt-0.5 text-amber-400" />}
                    <div className="min-w-0 flex-1">
                      <p className="text-sm text-slate-200">{it.title}</p>
                      <p className="truncate font-mono text-[11px] text-slate-500">{it.detail}</p>
                    </div>
                    <span className="flex-shrink-0 text-[11px] text-slate-500">{it.cluster.name}</span>
                  </Link>
                ))}
                {events.map(({ c, e }, idx) => (
                  <Link key={`e${idx}`} to={`/clusters/${c.id}`} className="flex items-start gap-3 px-5 py-3 hover:bg-white/[0.02]">
                    <span className="mt-1.5 h-1.5 w-1.5 flex-shrink-0 rounded-full" style={{ background: STATUS.warning }} />
                    <div className="min-w-0 flex-1">
                      <p className="text-sm text-slate-200">{e.reason} <span className="text-slate-500">· {e.kind} {e.object}</span></p>
                      <p className="line-clamp-1 text-[11px] text-slate-500">{e.message}</p>
                    </div>
                    <span className="flex-shrink-0 text-right text-[11px] text-slate-500">{c.name}<br />{relativeTime(e.last_seen)}</span>
                  </Link>
                ))}
              </div>
            )}
          </Panel>

          <Panel title="Recent upgrades" icon={<ArrowUpCircle size={14} />} padded={false}
            right={<Link to="/upgrades" className="inline-flex items-center gap-1 text-xs text-sky-400 hover:text-sky-300">All upgrades <ChevronRight size={12} /></Link>}>
            {recentUpgrades.length === 0 ? (
              <p className="px-5 py-8 text-sm text-slate-500">No upgrades yet. Start one from a cluster's detail page.</p>
            ) : (
              <div className="divide-y divide-white/[0.04]">
                {recentUpgrades.map(u => {
                  const st = UPGRADE_STATUS[u.status]
                  return (
                    <Link key={u.id} to={`/upgrades/${u.id}`} className="flex items-center gap-4 px-5 py-3 hover:bg-white/[0.02]">
                      <span className={`h-2 w-2 flex-shrink-0 rounded-full ${u.status === 'in_progress' ? 'animate-pulse' : ''}`} style={{ background: st?.color }} />
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-sm text-white">{u.cluster?.name ?? u.cluster_id}</p>
                        <p className="font-mono text-[11px] text-slate-500">
                          {shortVersion(u.current_version)} <ArrowRight size={9} className="inline" /> <span className="text-slate-300">{shortVersion(u.target_version)}</span>
                        </p>
                      </div>
                      <div className="text-right">
                        <p className="text-xs text-slate-300">{st?.label ?? u.status}</p>
                        <p className="text-[11px] text-slate-500">{relativeTime(u.created_at)} · {u.strategy}</p>
                      </div>
                    </Link>
                  )
                })}
              </div>
            )}
          </Panel>
        </div>
      </div>
    </Layout>
  )
}

// ── local pieces ──

function memShare(i: ClusterStats) {
  const used = i.metrics_available ? i.resources.memory_usage : i.resources.memory_requests
  return i.resources.memory_allocatable > 0 ? used / i.resources.memory_allocatable : 0
}

function Panel({ title, icon, right, children, className = '', padded = true }: {
  title: string; icon?: React.ReactNode; right?: React.ReactNode; children: React.ReactNode; className?: string; padded?: boolean
}) {
  return (
    <section className={`rounded-2xl border border-[#1f2937] bg-[#0f1723] ${className}`}>
      <header className="flex items-center justify-between gap-3 border-b border-white/5 px-5 py-3.5">
        <h2 className="flex items-center gap-2 text-sm font-semibold text-slate-200">
          {icon && <span className="text-slate-500">{icon}</span>}{title}
        </h2>
        {right}
      </header>
      <div className={padded ? 'p-5' : ''}>{children}</div>
    </section>
  )
}

function MiniStat({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <p className="font-mono text-sm text-slate-200">{value}</p>
      <p className="mt-0.5 text-[10px] uppercase tracking-wider text-slate-500">{label}</p>
    </div>
  )
}
