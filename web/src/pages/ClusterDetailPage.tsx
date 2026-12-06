import { useState } from 'react'
import { useParams, Link, useNavigate } from 'react-router-dom'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  getCluster, getClusterLive, getClusterInfo, getClusterVersions, createUpgrade,
  runPreflight, getDistroVersions, updateCluster, getClusterMirrors, calculatePlan, getClusterWorkloads,
  rotateAgentToken, getClusterIntelligence,
} from '../api/client'
import { AssessmentDetail, ReadinessPill } from './IntelligencePage'
import { AgentSetupPanel } from '../components/AgentSetup'
import { parseMinor } from '../api/version'
import type {
  WorkloadResponse, CompatStatus, Cluster, ClusterInfo, NodeInfo, EventSummary,
  PreflightResults, RegistryMirror, RancherInfo,
  ProxyMode,
} from '../api/types'
import { distroMeta, methodMeta } from '../api/distro'
import { Layout } from '../components/Layout'
import { UpgradeDialog } from '../components/UpgradeDialog'
import { PreflightCard } from '../components/PreflightCard'
import {
  ConnDot, DistroBadge, Meter, PodPhaseBar, StatTile, STATUS, TRACK,
  age, fmtBytes, fmtCPU, pct, relativeTime,
} from '../components/viz'
import {
  ArrowLeft, Cpu, Shield, ArrowUpCircle, ChevronRight,
  RefreshCw, Play, WifiOff, CheckCircle2, XCircle, AlertTriangle,
  Clock, Settings, GitBranch, Info, Server, ArrowRight, Globe, Database,
  Loader2, Package, Brain, CheckCheck, TriangleAlert, CircleHelp, Boxes,
  LayoutGrid, Layers, MemoryStick, Building2,
} from 'lucide-react'

type Tab = 'overview' | 'nodes' | 'workloads' | 'intel' | 'planner' | 'compat' | 'settings'

// ── Upgrade Path Planner (inline) ───────────────────────────────────────────

const riskColors = {
  low: 'text-emerald-400 bg-emerald-900/20 border-emerald-800',
  medium: 'text-yellow-400 bg-yellow-900/20 border-yellow-800',
  high: 'text-red-400 bg-red-900/20 border-red-800',
}

interface VersionGroup {
  minor: number
  label: string         // e.g. "v1.31.x"
  latest: string        // latest stable in this minor
  all: string[]
  distance: number      // minor hops from current
  recommended: boolean
}

function groupVersions(versions: string[], currentVersion: string): VersionGroup[] {
  const curMinor = parseMinor(currentVersion)
  const byMinor = new Map<number, string[]>()

  for (const v of versions) {
    const m = parseMinor(v)
    if (m < 0 || m <= curMinor) continue
    if (!byMinor.has(m)) byMinor.set(m, [])
    byMinor.get(m)!.push(v)
  }

  const groups: VersionGroup[] = []
  for (const [minor, vers] of byMinor) {
    const stable = vers.find(v => !v.includes('rc') && !v.includes('alpha') && !v.includes('beta')) ?? vers[0]
    groups.push({
      minor,
      label: `v1.${minor}.x`,
      latest: stable,
      all: vers,
      distance: minor - curMinor,
      recommended: minor === curMinor + 1,
    })
  }
  return groups.sort((a, b) => a.minor - b.minor)
}

function PlannerTab({ currentVersion, clusterId, distro, upgradeSupported, upgradeMethod, rancher, onStartUpgrade }: {
  currentVersion: string
  clusterId: string
  distro: string
  upgradeSupported: boolean
  upgradeMethod: string
  rancher?: RancherInfo
  onStartUpgrade: (targetVersion: string) => void
}) {
  const dm = distroMeta(distro)
  const mm = methodMeta(upgradeMethod)
  const [to, setTo] = useState('')
  const [rancherManaged, setRancherManaged] = useState(!!rancher?.managed)
  const [rancherVersion, setRancherVersion] = useState(rancher?.agent_version ?? '')
  const [submitted, setSubmitted] = useState(false)
  const [manualInput, setManualInput] = useState('')

  const { data: availableVersions = [], isFetching: versionsLoading } = useQuery<string[]>({
    queryKey: ['cluster-versions', clusterId],
    queryFn: () => getClusterVersions(clusterId),
    staleTime: 300_000,
  })

  const versionGroups = groupVersions(availableVersions, currentVersion)

  const { data: plan, isFetching, error } = useQuery({
    queryKey: ['plan', currentVersion, to, rancherManaged, rancherVersion],
    queryFn: () => calculatePlan(currentVersion, to, rancherManaged, rancherVersion),
    enabled: submitted && to !== '' && currentVersion !== '',
    retry: false,
  })

  const selectVersion = (v: string) => { setTo(v); setSubmitted(true) }

  const riskStyle = {
    low:    { bg: 'bg-emerald-900/30', border: 'border-emerald-700/60', text: 'text-emerald-300', badge: 'bg-emerald-900/40 text-emerald-400 border-emerald-700/50' },
    medium: { bg: 'bg-amber-900/20',   border: 'border-amber-700/60',   text: 'text-amber-300',   badge: 'bg-amber-900/30 text-amber-400 border-amber-700/50' },
    high:   { bg: 'bg-red-900/20',     border: 'border-red-700/60',     text: 'text-red-300',     badge: 'bg-red-900/30 text-red-400 border-red-700/50' },
  }

  return (
    <div className="grid grid-cols-1 xl:grid-cols-5 gap-6">
      {/* ── Left: version picker ── */}
      <div className="xl:col-span-2 space-y-4">
        <div className="card">
          <div className="flex items-center justify-between mb-4">
            <div className="flex items-center gap-2">
              <GitBranch size={15} className="text-indigo-400" />
              <h3 className="text-sm font-semibold text-slate-200">Select Target</h3>
            </div>
            {versionsLoading && <span className="text-[10px] text-slate-500">fetching…</span>}
          </div>

          {/* Current version pill */}
          <div className="flex items-center gap-2 p-3 rounded-xl bg-[#0d1117] border border-[#1f2937] mb-4">
            <div className="w-2 h-2 rounded-full bg-blue-400 flex-shrink-0" />
            <span className="text-xs text-slate-400">Current</span>
            <span className="font-mono text-sm text-blue-400 ml-auto">{currentVersion || '—'}</span>
          </div>

          {/* Version group cards */}
          {versionGroups.length > 0 ? (
            <div className="space-y-2">
              {versionGroups.map(g => {
                const isSelected = to === g.latest && submitted
                return (
                  <button
                    key={g.minor}
                    type="button"
                    onClick={() => selectVersion(g.latest)}
                    className={`w-full text-left p-3.5 rounded-xl border transition-all ${
                      isSelected
                        ? 'border-indigo-500/60 bg-indigo-600/10'
                        : g.recommended
                        ? 'border-emerald-800/50 bg-emerald-900/5 hover:bg-emerald-900/10 hover:border-emerald-700/60'
                        : 'border-[#1f2937] bg-[#0d1117] hover:border-[#374151] hover:bg-[#111827]'
                    }`}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <div>
                        <div className="flex items-center gap-2 flex-wrap">
                          <span className="font-mono text-sm font-semibold text-white">{g.latest}</span>
                          {g.recommended && !isSelected && (
                            <span className="text-[9px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded bg-emerald-900/40 border border-emerald-800/50 text-emerald-400">
                              Recommended
                            </span>
                          )}
                          {isSelected && (
                            <span className="text-[9px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded bg-indigo-900/40 border border-indigo-700/50 text-indigo-400">
                              Selected
                            </span>
                          )}
                        </div>
                        <p className="text-xs text-slate-500 mt-1">
                          {g.distance === 1 ? '1 minor hop' : `${g.distance} minor hops`}
                          {g.all.length > 1 && ` · ${g.all.length} patch releases`}
                        </p>
                      </div>
                      <div className={`w-6 h-6 rounded-full border flex items-center justify-center flex-shrink-0 mt-0.5 ${
                        isSelected ? 'border-indigo-500 bg-indigo-500' : 'border-[#374151]'
                      }`}>
                        {isSelected && <CheckCircle2 size={12} className="text-white" />}
                      </div>
                    </div>
                  </button>
                )
              })}
            </div>
          ) : !versionsLoading ? (
            <p className="text-xs text-slate-600 text-center py-4">No newer {dm.label} releases found on GitHub</p>
          ) : null}

          {/* Manual */}
          <div className="mt-4 pt-4 border-t border-[#1f2937]">
            <p className="text-[11px] text-slate-600 mb-2">Specific version:</p>
            <div className="flex gap-2">
              <input
                className="input font-mono text-xs flex-1"
                placeholder={dm.versionExample}
                value={manualInput}
                onChange={e => setManualInput(e.target.value)}
                onKeyDown={e => { if (e.key === 'Enter' && manualInput) selectVersion(manualInput) }}
              />
              <button className="btn btn-secondary text-xs px-3" disabled={!manualInput} onClick={() => selectVersion(manualInput)}>
                Go
              </button>
            </div>
          </div>
        </div>

        {/* Rancher option */}
        <div className="card-sm space-y-3">
          <div className="flex items-center gap-3">
            <input
              type="checkbox"
              id="rancher-inline"
              checked={rancherManaged}
              onChange={e => { setRancherManaged(e.target.checked); if (submitted) setSubmitted(false); setTimeout(() => setSubmitted(true), 50) }}
              className="w-4 h-4 rounded accent-indigo-500"
            />
            <label htmlFor="rancher-inline" className="text-sm text-slate-300 cursor-pointer select-none">
              Rancher-managed cluster
            </label>
            {rancher?.managed && (
              <span className="ml-auto rounded border border-emerald-500/30 bg-emerald-500/10 px-1.5 text-[10px] text-emerald-300">auto-detected</span>
            )}
          </div>
          {rancherManaged && (
            <div>
              <label className="label">Rancher Version</label>
              <input
                className="input text-xs"
                placeholder="e.g. v2.9.0"
                value={rancherVersion}
                onChange={e => { setRancherVersion(e.target.value); if (submitted && to) { setSubmitted(false); setTimeout(() => setSubmitted(true), 50) } }}
              />
            </div>
          )}
        </div>

        {mm.maxHop === 1 && (
          <div className="card-sm flex items-start gap-2 text-xs text-slate-400">
            <Info size={13} className="mt-0.5 flex-shrink-0 text-sky-400" />
            <span>{mm.label} upgrades one minor version per job. Start step 1, then come back for the next hop.</span>
          </div>
        )}
      </div>

      {/* ── Right: path visualization ── */}
      <div className="xl:col-span-3">
        {!to && !isFetching && (
          <div className="h-full flex flex-col items-center justify-center text-center py-20 text-slate-600">
            <GitBranch size={40} className="mb-4 opacity-20" />
            <p className="text-sm">Select a target version</p>
            <p className="text-xs mt-1 opacity-60">The safest path will appear here</p>
          </div>
        )}

        {isFetching && (
          <div className="h-full flex items-center justify-center py-20">
            <div className="text-center text-slate-500">
              <div className="w-8 h-8 border-2 border-indigo-500/40 border-t-indigo-500 rounded-full animate-spin mx-auto mb-3" />
              <p className="text-sm">Calculating path…</p>
            </div>
          </div>
        )}

        {error && (
          <div className="flex items-start gap-3 p-4 rounded-xl bg-red-900/20 border border-red-800/50 text-red-400 text-sm">
            <AlertTriangle size={16} className="flex-shrink-0 mt-0.5" />
            {(error as Error).message || 'Failed to calculate upgrade path'}
          </div>
        )}

        {plan && !isFetching && (
          <div className="space-y-5">
            {/* Summary banner */}
            <div className={`flex items-center gap-4 p-4 rounded-2xl border ${
              plan.feasible
                ? 'bg-emerald-900/10 border-emerald-800/30'
                : 'bg-red-900/10 border-red-800/30'
            }`}>
              {plan.feasible
                ? <CheckCircle2 size={22} className="text-emerald-400 flex-shrink-0" />
                : <AlertTriangle size={22} className="text-red-400 flex-shrink-0" />
              }
              <div className="flex-1 min-w-0">
                <p className={`font-semibold ${plan.feasible ? 'text-emerald-300' : 'text-red-300'}`}>
                  {plan.feasible
                    ? `${plan.total_steps} step${plan.total_steps !== 1 ? 's' : ''} to reach ${plan.to}`
                    : 'This upgrade path is not feasible'}
                </p>
                <p className="text-xs text-slate-500 font-mono mt-0.5">{plan.from} → {plan.to}</p>
              </div>
              {plan.feasible && (
                <div className="text-right flex-shrink-0">
                  <p className="text-2xl font-bold text-white">{plan.total_steps}</p>
                  <p className="text-[10px] text-slate-500 uppercase tracking-wide">steps</p>
                </div>
              )}
            </div>

            {/* Warnings */}
            {plan.warnings.map((w, i) => (
              <div key={i} className="flex items-start gap-2 px-4 py-3 rounded-xl bg-amber-900/10 border border-amber-800/30 text-xs text-amber-300">
                <AlertTriangle size={12} className="mt-0.5 flex-shrink-0 text-amber-400" />
                {w}
              </div>
            ))}

            {/* Visual path */}
            {plan.steps.length > 0 && (
              <div className="space-y-1.5">
                {/* Start node */}
                <div className="flex items-center gap-3 px-4 py-3 rounded-xl bg-[#0d1117] border border-[#1f2937]">
                  <div className="w-7 h-7 rounded-full bg-blue-900/40 border border-blue-700/50 flex items-center justify-center flex-shrink-0">
                    <div className="w-2 h-2 rounded-full bg-blue-400" />
                  </div>
                  <span className="font-mono text-sm text-blue-400 font-semibold">{plan.from}</span>
                  <span className="text-xs text-slate-600 ml-1">current</span>
                </div>

                {plan.steps.map((step, i) => {
                  const rs = riskStyle[step.risk]
                  const rancherBefore = plan.rancher_upgrades?.find(r => r.before_step === i)
                  const isLast = i === plan.steps.length - 1

                  return (
                    <div key={i}>
                      {/* Connector */}
                      <div className="flex items-center gap-3 px-4 py-1">
                        <div className="w-7 flex justify-center">
                          <div className="w-px h-5 bg-[#1f2937]" />
                        </div>
                        <ChevronRight size={11} className="text-slate-700 -ml-1" />
                      </div>

                      {/* Rancher banner */}
                      {rancherBefore && (
                        <div className="flex items-center gap-2 mx-1 mb-1.5 px-3 py-2 rounded-lg bg-orange-900/20 border border-orange-800/40 text-xs text-orange-300">
                          <AlertTriangle size={11} className="text-orange-400 flex-shrink-0" />
                          <span>Upgrade Rancher to <span className="font-mono font-semibold">{rancherBefore.required_version}</span> before this step</span>
                        </div>
                      )}

                      {/* Step node */}
                      <div className={`flex items-start gap-3 px-4 py-3 rounded-xl border ${rs.border} ${rs.bg}`}>
                        <div className={`w-7 h-7 rounded-full border ${rs.border} flex items-center justify-center flex-shrink-0 text-xs font-bold ${rs.text}`}>
                          {i + 1}
                        </div>
                        <div className="flex-1 min-w-0">
                          <div className="flex items-center gap-2 flex-wrap">
                            <span className={`font-mono text-sm font-semibold ${isLast ? 'text-white' : rs.text}`}>{step.to}</span>
                            <span className={`text-[10px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded border ${rs.badge}`}>
                              {step.risk} risk
                            </span>
                            {isLast && <span className="text-[10px] text-slate-500 uppercase tracking-wider">final</span>}
                          </div>
                          {step.notes.length > 0 && (
                            <ul className="mt-1.5 space-y-0.5">
                              {step.notes.map((note, j) => (
                                <li key={j} className="flex items-start gap-1.5 text-xs text-slate-400">
                                  <Info size={10} className="mt-0.5 flex-shrink-0 opacity-50" />
                                  {note}
                                </li>
                              ))}
                            </ul>
                          )}
                        </div>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}

            <div className="flex gap-3">
              <button onClick={() => { setTo(''); setSubmitted(false) }} className="btn btn-secondary flex-1 text-sm">
                Clear
              </button>
              {plan.feasible && upgradeSupported && plan.steps.length > 0 && (
                <button
                  onClick={() => onStartUpgrade(mm.maxHop < plan.total_steps ? plan.steps[0].to : plan.to)}
                  className="btn btn-primary flex-1 gap-2 text-sm admin-only"
                >
                  <ArrowUpCircle size={15} />
                  {mm.maxHop < plan.total_steps
                    ? <>Start step 1 → {plan.steps[0].to.split('+')[0]}</>
                    : <>Start upgrade to {plan.to.split('+')[0]}</>}
                </button>
              )}
            </div>
            {!upgradeSupported && <UnsupportedUpgrade distro={distro} rancherProvisioned={rancher?.provisioned} />}
          </div>
        )}
      </div>
    </div>
  )
}

// ── Compat Tab ───────────────────────────────────────────────────────────────

const CATEGORY_LABEL: Record<string, string> = {
  gitops: 'GitOps', security: 'Security', monitoring: 'Monitoring',
  storage: 'Storage', ingress: 'Ingress', rancher: 'Rancher',
  registry: 'Registry', cicd: 'CI/CD', other: 'Other',
}

const CATEGORY_COLOR: Record<string, string> = {
  gitops: 'text-indigo-400 bg-indigo-900/20 border-indigo-800/40',
  security: 'text-emerald-400 bg-emerald-900/20 border-emerald-800/40',
  monitoring: 'text-blue-400 bg-blue-900/20 border-blue-800/40',
  storage: 'text-amber-400 bg-amber-900/20 border-amber-800/40',
  ingress: 'text-purple-400 bg-purple-900/20 border-purple-800/40',
  rancher: 'text-teal-400 bg-teal-900/20 border-teal-800/40',
  registry: 'text-pink-400 bg-pink-900/20 border-pink-800/40',
  cicd: 'text-orange-400 bg-orange-900/20 border-orange-800/40',
  other: 'text-slate-400 bg-slate-800/40 border-slate-700/40',
}

function CompatIcon({ status }: { status: CompatStatus }) {
  if (status === 'ok')      return <CheckCheck size={15} className="text-emerald-400 flex-shrink-0" />
  if (status === 'warn')    return <TriangleAlert size={15} className="text-amber-400 flex-shrink-0" />
  if (status === 'break')   return <XCircle size={15} className="text-red-400 flex-shrink-0" />
  return <CircleHelp size={15} className="text-slate-500 flex-shrink-0" />
}

function CompatTab({ clusterId, currentVersion }: { clusterId: string; currentVersion: string }) {
  const [targetVersion, setTargetVersion] = useState('')
  const [checkTarget, setCheckTarget] = useState(false)

  const { data, isFetching, error, refetch } = useQuery<WorkloadResponse>({
    queryKey: ['workloads', clusterId, currentVersion, checkTarget ? targetVersion : ''],
    queryFn: () => getClusterWorkloads(clusterId, currentVersion, checkTarget && targetVersion ? targetVersion : undefined),
    staleTime: 60_000,
  })

  const tools = data?.tools ?? []
  const compatCurrent = data?.compat_current ?? []
  const compatTarget = data?.compat_target ?? []

  const getCompat = (toolName: string, list: typeof compatCurrent) =>
    list.find(c => c.tool === toolName || toolName.toLowerCase().includes(c.tool.toLowerCase()))

  if (isFetching && !data) {
    return (
      <div className="flex items-center justify-center py-20 text-slate-500">
        <Loader2 size={20} className="animate-spin mr-3" /> Scanning cluster workloads…
      </div>
    )
  }

  if (error) {
    return (
      <div className="flex items-center gap-3 p-4 rounded-xl bg-red-900/20 border border-red-800/50 text-red-400 text-sm max-w-xl">
        <AlertTriangle size={16} /> {(error as Error).message || 'Failed to scan workloads'}
      </div>
    )
  }

  return (
    <div className="max-w-4xl space-y-5">
      {/* Header controls */}
      <div className="flex items-center gap-4 flex-wrap">
        <div className="flex-1 flex items-center gap-3 p-3.5 rounded-xl bg-[#111827] border border-[#1f2937]">
          <div className="flex items-center gap-2 text-xs text-slate-500 flex-shrink-0">
            <Boxes size={13} /> Current
          </div>
          <span className="font-mono text-sm text-blue-400">{currentVersion || '—'}</span>
        </div>
        <div className="flex items-center gap-2">
          <input
            className="input font-mono text-xs w-52"
            placeholder="Check against target version…"
            value={targetVersion}
            onChange={e => { setTargetVersion(e.target.value); setCheckTarget(false) }}
            onKeyDown={e => { if (e.key === 'Enter' && targetVersion) { setCheckTarget(true); refetch() } }}
          />
          <button
            className="btn btn-secondary text-xs px-3"
            disabled={!targetVersion || isFetching}
            onClick={() => { setCheckTarget(true); refetch() }}
          >
            {isFetching ? <Loader2 size={12} className="animate-spin" /> : 'Check'}
          </button>
        </div>
      </div>

      {tools.length === 0 ? (
        <div className="text-center py-16 text-slate-600">
          <Package size={36} className="mx-auto mb-3 opacity-20" />
          <p className="text-sm">No Helm releases or known tools detected</p>
          <p className="text-xs mt-1 opacity-60">Helm v3 releases and well-known operators are auto-detected</p>
        </div>
      ) : (
        <>
          {/* Stats row */}
          {compatCurrent.length > 0 && (
            <div className="grid grid-cols-3 gap-3">
              {(['ok', 'warn', 'break'] as CompatStatus[]).map(s => {
                const count = compatCurrent.filter(c => c.status === s).length
                const cfgMap: Record<string, { label: string; cls: string; bg: string }> = {
                  ok:    { label: 'Compatible',  cls: 'text-emerald-400', bg: 'bg-emerald-900/10 border-emerald-800/30' },
                  warn:  { label: 'Check needed', cls: 'text-amber-400',   bg: 'bg-amber-900/10 border-amber-800/30' },
                  break: { label: 'Incompatible', cls: 'text-red-400',     bg: 'bg-red-900/10 border-red-800/30' },
                }
                const cfg = cfgMap[s]!
                return (
                  <div key={s} className={`flex items-center gap-3 p-3.5 rounded-xl border ${cfg.bg}`}>
                    <CompatIcon status={s} />
                    <div>
                      <p className={`text-xl font-bold ${cfg.cls}`}>{count}</p>
                      <p className="text-xs text-slate-500">{cfg.label}</p>
                    </div>
                  </div>
                )
              })}
            </div>
          )}

          {/* Tool table */}
          <div className="rounded-2xl border border-[#1f2937] bg-[#111827] overflow-hidden">
            <div className="grid grid-cols-12 gap-0 px-5 py-2.5 border-b border-[#1f2937] bg-[#0d1117]">
              <div className="col-span-3 text-xs text-slate-500 uppercase tracking-wider font-medium">Tool</div>
              <div className="col-span-2 text-xs text-slate-500 uppercase tracking-wider font-medium">Version</div>
              <div className="col-span-2 text-xs text-slate-500 uppercase tracking-wider font-medium">Namespace</div>
              <div className="col-span-1 text-xs text-slate-500 uppercase tracking-wider font-medium">Method</div>
              <div className="col-span-2 text-xs text-slate-500 uppercase tracking-wider font-medium">Current K8s</div>
              {checkTarget && targetVersion && (
                <div className="col-span-2 text-xs text-slate-500 uppercase tracking-wider font-medium">Target K8s</div>
              )}
            </div>

            {tools.map((tool, i) => {
              const cc = getCompat(tool.name, compatCurrent)
              const ct = checkTarget ? getCompat(tool.name, compatTarget) : undefined
              const catCls = CATEGORY_COLOR[tool.category] ?? CATEGORY_COLOR.other

              return (
                <div
                  key={i}
                  className={`grid grid-cols-12 gap-0 px-5 py-3.5 items-center ${
                    i < tools.length - 1 ? 'border-b border-[#1a2234]' : ''
                  } hover:bg-[#161f30] transition-colors`}
                >
                  {/* Name + category */}
                  <div className="col-span-3">
                    <div className="flex items-center gap-2">
                      <Package size={13} className="text-slate-500 flex-shrink-0" />
                      <span className="text-sm font-medium text-white truncate">{tool.name}</span>
                    </div>
                    <div className="flex items-center gap-1.5 mt-0.5 pl-5">
                      <span className={`text-[9px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded border ${catCls}`}>
                        {CATEGORY_LABEL[tool.category] ?? tool.category}
                      </span>
                      {tool.release_name !== tool.name && (
                        <span className="text-[10px] text-slate-600 font-mono truncate">{tool.release_name}</span>
                      )}
                    </div>
                  </div>

                  {/* Version */}
                  <div className="col-span-2">
                    <span className="font-mono text-xs text-slate-300">{tool.app_version || '—'}</span>
                    {tool.chart_version && tool.chart_version !== tool.app_version && (
                      <p className="text-[10px] text-slate-600 mt-0.5 font-mono">chart {tool.chart_version}</p>
                    )}
                  </div>

                  {/* Namespace */}
                  <div className="col-span-2">
                    <span className="font-mono text-xs text-slate-500">{tool.namespace}</span>
                  </div>

                  {/* Method */}
                  <div className="col-span-1">
                    <span className={`text-[10px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded border ${
                      tool.method === 'helm'
                        ? 'text-blue-400 bg-blue-900/20 border-blue-800/40'
                        : 'text-slate-400 bg-slate-800 border-slate-700'
                    }`}>{tool.method}</span>
                  </div>

                  {/* Current compat */}
                  <div className="col-span-2">
                    {cc ? (
                      <div className="flex items-start gap-1.5">
                        <CompatIcon status={cc.status} />
                        <div>
                          <p className="text-xs text-slate-300">
                            {cc.status === 'ok' ? 'OK' : cc.status === 'warn' ? 'Warn' : cc.status === 'break' ? 'Break' : '—'}
                          </p>
                          <p className="text-[10px] text-slate-500 leading-tight mt-0.5">{cc.note}</p>
                        </div>
                      </div>
                    ) : (
                      <span className="text-xs text-slate-600">—</span>
                    )}
                  </div>

                  {/* Target compat */}
                  {checkTarget && targetVersion && (
                    <div className="col-span-2">
                      {ct ? (
                        <div className="flex items-start gap-1.5">
                          <CompatIcon status={ct.status} />
                          <div>
                            <p className="text-xs text-slate-300">
                              {ct.status === 'ok' ? 'OK' : ct.status === 'warn' ? 'Warn' : ct.status === 'break' ? 'Break' : '—'}
                            </p>
                            <p className="text-[10px] text-slate-500 leading-tight mt-0.5">{ct.note}</p>
                          </div>
                        </div>
                      ) : (
                        <span className="text-xs text-slate-600">—</span>
                      )}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
          <p className="text-xs text-slate-600">
            Detected {tools.length} workload{tools.length !== 1 ? 's' : ''} via Helm secrets and namespace scan.
            Compatibility matrix covers ArgoCD, cert-manager, Rancher, ingress-nginx, Longhorn, Velero, Flux, Harbor.
          </p>
        </>
      )}
    </div>
  )
}

// ── Agent ───────────────────────────────────────────────────────────────────

function AgentCard({ cluster }: { cluster: Cluster }) {
  const [serverURL, setServerURL] = useState('')
  const rotate = useMutation({ mutationFn: () => rotateAgentToken(cluster.id, serverURL || undefined) })
  const a = cluster.agent
  return (
    <div className="card">
      <div className="mb-3 flex items-center gap-2">
        <Globe size={15} className="text-indigo-400" />
        <h3 className="text-sm font-semibold text-slate-200">Kubetide agent</h3>
        <span className={`ml-auto rounded-md px-2 py-0.5 text-xs ${a ? 'bg-emerald-900/30 text-emerald-300' : 'bg-slate-800 text-slate-400'}`}>
          {a ? 'connected' : 'not connected'}
        </span>
      </div>
      {a && (
        <p className="mb-3 text-xs text-slate-400">
          Agent {a.agent_version || '?'} from <span className="font-mono">{a.remote_addr}</span>, connected {relativeTime(a.connected_at)} to replica <span className="font-mono">{a.replica_id}</span>.
        </p>
      )}
      {rotate.data ? <AgentSetupPanel setup={rotate.data} /> : (
        <div className="space-y-2">
          <p className="text-xs text-slate-500">
            Generate a new manifest to (re)install the agent. This issues a new token: the old one stops working and a connected agent is dropped until the new manifest is applied.
          </p>
          <div className="flex gap-2">
            <input className="input flex-1 text-xs" placeholder="Kubetide URL as seen from the cluster (optional)" value={serverURL} onChange={e => setServerURL(e.target.value)} />
            <button className="btn-secondary btn-sm admin-only" disabled={rotate.isPending}
              onClick={() => { if (confirm('Issue a new agent token? The current agent disconnects until the new manifest is applied.')) rotate.mutate() }}>
              {rotate.isPending ? 'Generating…' : 'New manifest'}
            </button>
          </div>
        </div>
      )}
    </div>
  )
}

// ── Readiness (upgrade intelligence) ─────────────────────────────────────────

function IntelTab({ clusterId }: { clusterId: string }) {
  const { data: a, isLoading } = useQuery({
    queryKey: ['cluster-intel', clusterId], queryFn: () => getClusterIntelligence(clusterId), refetchInterval: 30_000,
  })
  if (isLoading || !a) return <div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <ReadinessPill r={a.readiness} />
        {a.recommended_target && <span className="text-sm text-slate-400">next version <span className="font-mono text-cyan-300">{a.recommended_target}</span></span>}
        {a.current_version && !a.supported && <span className="text-xs text-orange-300">out of upstream support</span>}
        <span className="ml-auto text-xs text-slate-500">urgency {a.urgency}</span>
      </div>
      <div className="overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723]"><AssessmentDetail a={a} /></div>
    </div>
  )
}

// ── Settings Tab ─────────────────────────────────────────────────────────────

function SettingsTab({ clusterId, cluster }: { clusterId: string; cluster: Cluster }) {
  const dm = distroMeta(cluster.distro)
  const qc = useQueryClient()
  const [form, setForm] = useState({
    name: cluster.name,
    api_endpoint: cluster.api_endpoint,
    ca_cert: cluster.ca_cert ?? '',
    token: '',
    environment: cluster.environment ?? '',
    proxy_mode: (cluster.proxy_mode ?? '') as ProxyMode,
    proxy_url: cluster.proxy_url ?? '',
    proxy_username: cluster.proxy_username ?? '',
    proxy_password: '',
    no_proxy: cluster.no_proxy ?? '',
  })
  const [saved, setSaved] = useState(false)

  const { mutate, isPending, error } = useMutation({
    mutationFn: () => {
      const { proxy_password, ...rest } = form
      return updateCluster(clusterId, proxy_password ? form : rest)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['cluster', clusterId] })
      qc.invalidateQueries({ queryKey: ['clusters'] })
      setSaved(true)
      setTimeout(() => setSaved(false), 3000)
    },
  })

  const { data: mirrors = [], isFetching: mirrorsFetching } = useQuery<RegistryMirror[]>({
    queryKey: ['cluster-mirrors', clusterId],
    queryFn: () => getClusterMirrors(clusterId),
    retry: false,
  })

  return (
    <div className="max-w-2xl space-y-6">
      {cluster.mode === 'agent' && <AgentCard cluster={cluster} />}
      {/* Edit form */}
      <div className="card">
        <div className="flex items-center gap-2 mb-4">
          <Settings size={15} className="text-indigo-400" />
          <h3 className="text-sm font-semibold text-slate-200">Cluster Configuration</h3>
        </div>
        <div className="space-y-3">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="label">Name</label>
              <input className="input" value={form.name} onChange={e => setForm(f => ({ ...f, name: e.target.value }))} />
            </div>
            <div>
              <label className="label">API Endpoint</label>
              <input className="input font-mono text-xs" value={form.api_endpoint} onChange={e => setForm(f => ({ ...f, api_endpoint: e.target.value }))} />
            </div>
          </div>
          <div>
            <label className="label">Service Account Token (leave empty to keep existing)</label>
            <textarea
              className="input font-mono text-xs"
              rows={3}
              placeholder="eyJhbGci... (leave empty to keep current token)"
              value={form.token}
              onChange={e => setForm(f => ({ ...f, token: e.target.value }))}
            />
          </div>
          <div>
            <label className="label">CA Certificate (PEM, leave empty to skip TLS verify)</label>
            <textarea
              className="input font-mono text-xs"
              rows={3}
              placeholder="-----BEGIN CERTIFICATE-----..."
              value={form.ca_cert}
              onChange={e => setForm(f => ({ ...f, ca_cert: e.target.value }))}
            />
          </div>
          <div>
            <label className="label">Environment</label>
            <select className="input" value={form.environment} onChange={e => setForm(f => ({ ...f, environment: e.target.value }))}>
              <option value="">Guess from the name</option>
              <option value="dev">Development</option>
              <option value="staging">Staging</option>
              <option value="prod">Production</option>
            </select>
            <p className="mt-1 text-[11px] text-slate-500">Orders rollouts in the intelligence plan: dev → staging → production.</p>
          </div>
          {cluster.mode !== 'agent' && (
            <div className="rounded-xl border border-white/5 p-3 space-y-3">
              <div>
                <label className="label">Proxy to the API server</label>
                <div className="grid grid-cols-3 gap-1 rounded-lg bg-black/20 p-1">
                  {([['', 'Global setting'], ['custom', 'Custom proxy'], ['direct', 'Direct (no proxy)']] as const).map(([v, l]) => (
                    <button key={v} type="button" onClick={() => setForm(f => ({ ...f, proxy_mode: v }))}
                      className={`rounded-md py-1.5 text-xs ${form.proxy_mode === v ? 'bg-cyan-600/20 text-cyan-300' : 'text-slate-500 hover:text-slate-300'}`}>{l}</button>
                  ))}
                </div>
              </div>
              {form.proxy_mode === 'custom' && (
                <div className="grid grid-cols-2 gap-3">
                  <div className="col-span-2">
                    <label className="label">Proxy URL</label>
                    <input className="input font-mono text-xs" placeholder="http://proxy.dc2.corp:3128" value={form.proxy_url} onChange={e => setForm(f => ({ ...f, proxy_url: e.target.value }))} />
                  </div>
                  <div>
                    <label className="label">Username</label>
                    <input className="input" autoComplete="off" value={form.proxy_username} onChange={e => setForm(f => ({ ...f, proxy_username: e.target.value }))} />
                  </div>
                  <div>
                    <label className="label">Password</label>
                    <input className="input" type="password" autoComplete="new-password" placeholder="leave empty to keep" value={form.proxy_password} onChange={e => setForm(f => ({ ...f, proxy_password: e.target.value }))} />
                  </div>
                  <div className="col-span-2">
                    <label className="label">No proxy</label>
                    <input className="input font-mono text-xs" placeholder="10.0.0.0/8,.corp.local" value={form.no_proxy} onChange={e => setForm(f => ({ ...f, no_proxy: e.target.value }))} />
                  </div>
                </div>
              )}
            </div>
          )}
          {error && (
            <p className="text-xs text-red-400">{(error as any).response?.data?.error || (error as Error).message || 'Update failed'}</p>
          )}
          <button
            className="btn btn-primary admin-only"
            disabled={isPending}
            onClick={() => mutate()}
          >
            {isPending ? 'Saving...' : saved ? '✓ Saved' : 'Save Changes'}
          </button>
        </div>
      </div>

      {/* Registry mirrors from cluster */}
      <div className="card">
        <div className="flex items-center gap-2 mb-4">
          <Database size={15} className="text-indigo-400" />
          <h3 className="text-sm font-semibold text-slate-200">Registry Mirrors</h3>
          <span className="text-[10px] text-slate-500 bg-[#1f2937] px-2 py-0.5 rounded-full ml-auto">
            {dm.configMapName ? `From kube-system/${dm.configMapName}` : 'registries ConfigMap'}
          </span>
        </div>

        {mirrorsFetching ? (
          <p className="text-xs text-slate-500 py-3">Reading cluster mirrors...</p>
        ) : mirrors.length === 0 ? (
          <div className="py-4 text-center text-slate-600">
            <Globe size={20} className="mx-auto mb-2 opacity-30" />
            <p className="text-xs">No mirror configuration detected</p>
            <p className="text-[10px] mt-1 opacity-60">
              Create a ConfigMap <code className="text-slate-500">kube-system/{dm.configMapName ?? 'registries'}</code> with a <code className="text-slate-500">registries.yaml</code> key
            </p>
          </div>
        ) : (
          <div className="space-y-2">
            {mirrors.map((m, i) => (
              <div key={i} className="p-3 rounded-xl bg-[#111827] border border-[#1f2937]">
                <div className="flex items-center gap-2 mb-1.5">
                  <Server size={12} className="text-slate-500" />
                  <span className="text-xs font-mono font-semibold text-slate-300">{m.source}</span>
                  <ArrowRight size={10} className="text-slate-600" />
                </div>
                <div className="space-y-1 pl-5">
                  {m.endpoints.map((ep, j) => (
                    <span key={j} className="block text-xs text-indigo-300 font-mono">{ep}</span>
                  ))}
                </div>
              </div>
            ))}
            <p className="text-[10px] text-slate-600 mt-2">
              Go to <Link to="/registries" className="text-indigo-400 hover:underline">Registries</Link> to add these mirrors and run image pre-checks.
            </p>
          </div>
        )}

        {/* Info box for create form context */}
        <div className="mt-4 p-3 rounded-xl bg-[#0d1117] border border-[#1f2937]">
          <p className="text-[11px] text-slate-500">
            <span className="text-slate-400 font-medium">Configuring mirrors:</span>{' '}
            {dm.registriesPath
              ? <>Create <code className="text-slate-400">{dm.registriesPath}</code> on each node.</>
              : <>{dm.label} configures registry mirrors in its containerd config on each node.</>}
            For Kubetide to discover them automatically, also create a ConfigMap:
          </p>
          <pre className="text-[10px] text-slate-500 mt-2 font-mono leading-relaxed">{`kubectl create configmap ${dm.configMapName ?? 'registries'} \\
  --from-file=registries.yaml \\
  -n kube-system`}</pre>
        </div>
      </div>
    </div>
  )
}

// ── Main Page ─────────────────────────────────────────────────────────────────

type MainTab = Tab

export function ClusterDetailPage() {
  const { id } = useParams<{ id: string }>()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [tab, setTab] = useState<MainTab>('overview')
  const [showUpgradeForm, setShowUpgradeForm] = useState(false)
  const [upgradeTarget, setUpgradeTarget] = useState<string | undefined>()
  const [preflightResults, setPreflightResults] = useState<PreflightResults | null>(null)

  const { data: cluster, isLoading } = useQuery({
    queryKey: ['cluster', id],
    queryFn: () => getCluster(id!),
    refetchInterval: 30_000,
  })

  const { data: info, refetch: refetchInfo, isFetching: infoFetching, dataUpdatedAt } = useQuery({
    queryKey: ['cluster-info', id],
    queryFn: () => getClusterInfo(id!),
    enabled: !!cluster && cluster.status === 'connected',
    refetchInterval: 15_000,
  })

  // bypasses the shared inventory and reads the API server now
  const liveRefresh = useMutation({
    mutationFn: () => Promise.all([getClusterLive(id!), getClusterInfo(id!, true)]),
    onSuccess: ([c, i]) => { qc.setQueryData(['cluster', id], c); qc.setQueryData(['cluster-info', id], i) },
  })

  const { data: versionInfo } = useQuery({
    queryKey: ['distro-versions', cluster?.distro],
    queryFn: () => getDistroVersions(cluster!.distro),
    enabled: !!cluster,
    staleTime: 600_000,
  })


  const preflightMut = useMutation({
    mutationFn: () => runPreflight(id!),
    onSuccess: (data) => setPreflightResults(data),
  })


  if (isLoading) return <Layout><div className="py-20 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div></Layout>
  if (!cluster) return <Layout><div className="py-20 text-center text-red-400">Cluster not found</div></Layout>

  const dm = distroMeta(cluster.distro)
  const behind = cluster.versions_behind ?? 0
  const stable = cluster.latest_stable || versionInfo?.stable || ''
  const mm = methodMeta(cluster.upgrade_method)
  const curMinor = parseMinor(cluster.current_version)
  const rancher = cluster.rancher

  const tabs: { id: MainTab; label: string; icon: typeof GitBranch; count?: number }[] = [
    { id: 'overview',  label: 'Overview',      icon: LayoutGrid },
    { id: 'nodes',     label: 'Nodes',         icon: Server, count: info?.nodes.length },
    { id: 'workloads', label: 'Workloads',     icon: Boxes, count: (info?.problem_pods?.length ?? 0) || undefined },
    { id: 'intel',     label: 'Readiness',     icon: Brain },
    { id: 'planner',   label: 'Upgrade path',  icon: GitBranch },
    { id: 'compat',    label: 'Compatibility', icon: Package },
    { id: 'settings',  label: 'Settings',      icon: Settings },
  ]

  const handleStartUpgrade = (targetVersion: string) => {
    setUpgradeTarget(targetVersion)
    setShowUpgradeForm(true)
  }

  return (
    <Layout>
      {showUpgradeForm && <UpgradeDialog cluster={cluster} initialTarget={upgradeTarget} onClose={() => setShowUpgradeForm(false)} />}
      {/* ── Hero ── */}
      <div className="border-b border-[#1f2937] bg-gradient-to-b from-[#0b1622] to-transparent">
        <div className="mx-auto max-w-[1400px] px-8 pt-5 pb-0">
          <Link to="/clusters" className="inline-flex items-center gap-1 text-xs text-slate-500 hover:text-slate-300">
            <ArrowLeft size={12} /> Clusters
          </Link>

          <div className="mt-3 flex flex-wrap items-start justify-between gap-6">
            <div className="flex min-w-0 items-start gap-4">
              <div className="flex h-12 w-12 flex-shrink-0 items-center justify-center rounded-xl border border-white/10 font-mono text-sm font-bold text-white"
                style={{ background: `${dm.color}22`, boxShadow: `inset 0 0 0 1px ${dm.color}55` }}>
                {dm.short}
              </div>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2.5">
                  <h1 className="truncate text-2xl font-semibold tracking-tight text-white">{cluster.name}</h1>
                  <DistroBadge distro={cluster.distro} size="md" />
                  <span className="inline-flex items-center gap-1.5 rounded-md border border-white/10 bg-white/[0.03] px-2 py-0.5 text-xs text-slate-300">
                    <ConnDot status={cluster.status} /> {cluster.status}
                  </span>
                  {rancher?.managed && (
                    <span className="inline-flex items-center gap-1.5 rounded-md border border-sky-500/30 bg-sky-500/10 px-2 py-0.5 text-xs text-sky-300"
                      title={rancher.server_url}>
                      <Building2 size={12} /> Rancher {rancher.mode} {rancher.agent_version && <span className="font-mono">{rancher.agent_version}</span>}
                    </span>
                  )}
                </div>
                <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-500">
                  <span className="inline-flex items-center gap-1.5 font-mono"><Globe size={12} />
                    {cluster.mode === 'agent'
                      ? (cluster.agent ? `via agent ${cluster.agent.agent_version} · ${cluster.agent.remote_addr}` : 'agent not connected')
                      : cluster.api_endpoint}
                  </span>
                  {cluster.stale && cluster.last_error && (
                    <span className="text-amber-400" title={cluster.last_error}>showing last known state · {cluster.failures} failed read{cluster.failures === 1 ? '' : 's'}</span>
                  )}
                  {info?.created_at && <span className="inline-flex items-center gap-1.5"><Clock size={12} /> up {age(info.created_at)}</span>}
                  <span>{dm.vendor}</span>
                  {(info?.observed_at || dataUpdatedAt > 0) && (
                    <span className="text-slate-600" title="Pages share one read of the cluster; use refresh to read it live">
                      read from cluster {relativeTime(info?.observed_at ?? new Date(dataUpdatedAt).toISOString())}
                    </span>
                  )}
                </div>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <button className="btn-secondary btn-sm" onClick={() => liveRefresh.mutate()} disabled={liveRefresh.isPending} title="Read the cluster live now">
                <RefreshCw size={13} className={infoFetching || liveRefresh.isPending ? 'animate-spin' : ''} />
              </button>
              <button className="btn-secondary btn-sm" onClick={() => preflightMut.mutate()} disabled={preflightMut.isPending || cluster.status !== 'connected'}>
                <Shield size={13} /> {preflightMut.isPending ? 'Running…' : 'Pre-flight'}
              </button>
              <button
                className="btn-primary btn-sm admin-only"
                onClick={() => { setUpgradeTarget(undefined); setShowUpgradeForm(true) }}
                disabled={!cluster.upgrade_supported || cluster.status !== 'connected'}
                title={cluster.upgrade_supported ? `via ${mm.label}` : rancher?.provisioned ? 'Provisioned by Rancher — upgrade from Rancher' : `Kubetide supports only k3s and RKE2 upgrades for now — ${dm.label} is not supported yet`}
              >
                <ArrowUpCircle size={13} /> Upgrade
              </button>
            </div>
          </div>

          {/* version strip */}
          <div className="mt-5 grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-[#1f2937] bg-[#1f2937] md:grid-cols-4">
            <VersionCell label="Running" value={cluster.current_version || '—'} sub={info?.version_skew ? 'nodes on mixed versions' : 'all nodes aligned'} warn={info?.version_skew} />
            <VersionCell label={`${dm.label} stable`} value={stable || '—'} sub={versionInfo?.source === 'fallback' ? 'offline fallback' : 'from GitHub releases'} />
            <VersionCell label="Latest release" value={cluster.latest_version || versionInfo?.latest || '—'} />
            <div className="bg-[#0b1320] px-4 py-3">
              <p className="text-[10px] uppercase tracking-wider text-slate-500">Status</p>
              {!cluster.current_version ? (
                <p className="mt-1 text-sm text-slate-500">unknown</p>
              ) : behind === 0 ? (
                <p className="mt-1 inline-flex items-center gap-1.5 text-sm font-medium text-emerald-400"><CheckCircle2 size={14} /> Up to date</p>
              ) : (
                <button onClick={() => setTab('planner')} className={`mt-1 inline-flex items-center gap-1.5 text-sm font-medium ${behind >= 3 ? 'text-red-400' : 'text-amber-400'} hover:underline`}>
                  <AlertTriangle size={14} /> {behind} minor{behind > 1 ? 's' : ''} behind <ArrowRight size={12} />
                </button>
              )}
              <p className="mt-0.5 text-[11px] text-slate-500">
                {rancher?.provisioned ? 'upgrades managed by Rancher' : cluster.upgrade_supported ? `upgrades via ${mm.label}` : 'not supported yet (k3s/RKE2 only)'}
              </p>
            </div>
          </div>

          {/* tabs */}
          <div className="mt-4 flex gap-1 overflow-x-auto">
            {tabs.map(t => (
              <button
                key={t.id}
                onClick={() => setTab(t.id)}
                className={`-mb-px flex items-center gap-2 whitespace-nowrap border-b-2 px-3.5 py-2.5 text-sm font-medium transition-colors ${
                  tab === t.id ? 'border-sky-400 text-white' : 'border-transparent text-slate-500 hover:text-slate-300'
                }`}
              >
                <t.icon size={14} />
                {t.label}
                {t.count !== undefined && (
                  <span className={`rounded px-1.5 text-[10px] tabular-nums ${tab === t.id ? 'bg-sky-400/15 text-sky-300' : 'bg-white/5 text-slate-500'}`}>{t.count}</span>
                )}
              </button>
            ))}
          </div>
        </div>
      </div>

      <div className="mx-auto max-w-[1400px] px-8 py-6">
        {cluster.status !== 'connected' && (
          <div className="mb-6 flex items-start gap-3 rounded-xl border border-red-900/50 bg-red-950/30 p-4 text-sm text-red-300">
            <WifiOff size={16} className="mt-0.5 flex-shrink-0" />
            <div>
              <p className="font-medium">Cluster is not reachable</p>
              <p className="mt-0.5 font-mono text-xs text-red-400/70">{cluster.status_message || cluster.api_endpoint}</p>
            </div>
          </div>
        )}

        {rancher?.managed && (
          <div className={`mb-6 flex items-start gap-3 rounded-xl border p-4 text-sm ${
            rancher.provisioned ? 'border-amber-500/30 bg-amber-500/[0.06] text-amber-200' : 'border-sky-500/25 bg-sky-500/[0.05] text-sky-200'
          }`}>
            <Building2 size={16} className="mt-0.5 flex-shrink-0" />
            <div className="min-w-0 flex-1">
              <p className="font-medium">
                {rancher.mode === 'local' ? 'This is a Rancher management (local) cluster'
                  : rancher.provisioned ? 'Provisioned by Rancher' : 'Imported into Rancher'}
                {rancher.agent_version && <span className="ml-2 font-mono text-xs opacity-80">{rancher.agent_version}</span>}
                {!rancher.agent_ready && <span className="ml-2 text-xs text-red-300">agent not ready</span>}
              </p>
              <p className="mt-0.5 text-xs opacity-80">
                {rancher.provisioned
                  ? 'Rancher owns this cluster\'s Kubernetes version and will revert out-of-band upgrades. Change the version from Rancher\'s cluster management instead.'
                  : `Kubetide can upgrade it, but the target must be supported by Rancher ${rancher.agent_version ?? ''}. The upgrade path accounts for this automatically.`}
              </p>
              {rancher.server_url && <p className="mt-1 truncate font-mono text-[11px] opacity-60">{rancher.server_url}{rancher.cluster_id ? ` · ${rancher.cluster_id}` : ''}</p>}
            </div>
          </div>
        )}

        {tab === 'overview' && (
          <OverviewTab
            info={info}
            cluster={cluster}
            preflightResults={preflightResults}
            onTab={setTab}
            upgradePanel={null}
          />
        )}

        {tab === 'nodes' && <NodesTab info={info} />}
        {tab === 'workloads' && <WorkloadsTab info={info} />}

        {tab === 'planner' && (
          <PlannerTab
            currentVersion={cluster.current_version || ''}
            clusterId={id!}
            distro={cluster.distro}
            upgradeSupported={cluster.upgrade_supported}
            upgradeMethod={cluster.upgrade_method}
            rancher={rancher}
            onStartUpgrade={handleStartUpgrade}
          />
        )}
        {tab === 'compat' && <CompatTab clusterId={id!} currentVersion={cluster.current_version || ''} />}
        {tab === 'intel' && <IntelTab clusterId={id!} />}
        {tab === 'settings' && <SettingsTab clusterId={id!} cluster={cluster} />}
      </div>
    </Layout>
  )
}

function VersionCell({ label, value, sub, warn }: { label: string; value: string; sub?: string; warn?: boolean }) {
  return (
    <div className="bg-[#0b1320] px-4 py-3">
      <p className="text-[10px] uppercase tracking-wider text-slate-500">{label}</p>
      <p className="mt-1 truncate font-mono text-sm text-white" title={value}>{value}</p>
      {sub && <p className={`mt-0.5 text-[11px] ${warn ? 'text-amber-400' : 'text-slate-500'}`}>{sub}</p>}
    </div>
  )
}

function UnsupportedUpgrade({ distro, rancherProvisioned }: { distro: string; rancherProvisioned?: boolean }) {
  const dm = distroMeta(distro)
  const how: Record<string, string> = {
    k0s: 'Upgrade k0s with k0sctl (`k0sctl apply` with a new version) or the k0s Autopilot operator.',
    k8s: 'Upgrade kubeadm clusters with `kubeadm upgrade plan` / `kubeadm upgrade apply`, then upgrade kubelets node by node.',
  }
  if (rancherProvisioned) {
    return (
      <div className="space-y-2 text-sm">
        <p className="flex items-center gap-2 text-amber-300"><Building2 size={14} /> Upgrade this cluster from Rancher</p>
        <p className="text-xs leading-relaxed text-slate-400">
          Rancher provisioned this cluster and reconciles its Kubernetes version. Kubetide won't start an upgrade that Rancher would roll back.
        </p>
      </div>
    )
  }
  return (
    <div className="space-y-2 text-sm">
      <p className="flex items-center gap-2 text-amber-300"><Info size={14} /> Kubetide doesn't upgrade {dm.label} clusters yet</p>
      <p className="text-xs leading-relaxed text-slate-400">
        Automated upgrades currently cover distros that run system-upgrade-controller (k3s, RKE2). You can still monitor this cluster, run pre-flight checks and plan the upgrade path.
      </p>
      {how[distro] && <p className="rounded-lg border border-white/5 bg-black/20 p-2.5 text-xs text-slate-400">{how[distro]}</p>}
    </div>
  )
}

// ── Overview tab ─────────────────────────────────────────────────────────────

function OverviewTab({ info, cluster, preflightResults, upgradePanel, onTab }: {
  info?: ClusterInfo
  cluster: Cluster
  preflightResults: PreflightResults | null
  upgradePanel: React.ReactNode
  onTab: (t: Tab) => void
}) {
  if (!info) {
    return cluster.status === 'connected'
      ? <div className="flex items-center justify-center py-20 text-slate-500"><Loader2 size={18} className="mr-3 animate-spin" /> Reading cluster state…</div>
      : null
  }

  const r = info.resources
  const w = info.workloads
  const notReady = info.nodes.length - info.ready_count

  return (
    <div className="space-y-6">
      {/* KPIs */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatTile
          label="Nodes"
          value={<>{info.ready_count}<span className="text-lg text-slate-500">/{info.nodes.length}</span></>}
          sub={`${info.server_count} control-plane · ${info.agent_count} worker`}
          icon={<Server size={15} />}
          tone={notReady ? 'critical' : 'good'}
        >
          <div className="flex h-2.5 gap-[2px]">
            {info.nodes.map(n => (
              <div key={n.name} className="h-full flex-1 first:rounded-l-full last:rounded-r-full" title={`${n.name}: ${n.status}`}
                style={{ background: n.status === 'Ready' ? STATUS.good : STATUS.critical }} />
            ))}
          </div>
        </StatTile>
        <StatTile
          label="Pods"
          value={info.pod_count}
          sub={`${info.namespace_count} namespaces · ${info.pod_count}/${r.pod_capacity} slots`}
          icon={<Boxes size={15} />}
          tone={info.pods.failed ? 'critical' : info.pods.pending ? 'warning' : 'good'}
        >
          <PodPhaseBar pods={info.pods} />
        </StatTile>
        <StatTile label="CPU" value={info.metrics_available ? fmtCPU(r.cpu_usage) : fmtCPU(r.cpu_requests)}
          sub={info.metrics_available ? `in use of ${fmtCPU(r.cpu_allocatable)}` : `requested of ${fmtCPU(r.cpu_allocatable)} · no metrics-server`}
          icon={<Cpu size={15} />}>
          <Meter label={info.metrics_available ? 'usage' : 'requests'} usage={r.cpu_usage} requests={r.cpu_requests} total={r.cpu_allocatable} format={fmtCPU} compact />
        </StatTile>
        <StatTile label="Memory" value={info.metrics_available ? fmtBytes(r.memory_usage) : fmtBytes(r.memory_requests)}
          sub={info.metrics_available ? `in use of ${fmtBytes(r.memory_allocatable)}` : `requested of ${fmtBytes(r.memory_allocatable)}`}
          icon={<MemoryStick size={15} />}>
          <Meter label={info.metrics_available ? 'usage' : 'requests'} usage={r.memory_usage} requests={r.memory_requests} total={r.memory_allocatable} format={fmtBytes} compact />
        </StatTile>
      </div>

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-3">
        {/* Nodes */}
        <div className="space-y-6 xl:col-span-2">
          <Section title="Nodes" icon={<Server size={14} />} right={<button className="text-xs text-sky-400 hover:text-sky-300" onClick={() => onTab('nodes')}>Details →</button>}>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {info.nodes.map(n => <NodeCard key={n.name} n={n} />)}
            </div>
          </Section>

          {preflightResults && (
            <PreflightCard checks={preflightResults.checks} passed={preflightResults.passed} summary={preflightResults.summary} />
          )}

          <Section title="Recent warnings" icon={<AlertTriangle size={14} />} padded={false}
            right={<button className="text-xs text-sky-400 hover:text-sky-300" onClick={() => onTab('workloads')}>All events →</button>}>
            <EventList events={(info.events ?? []).slice(0, 6)} />
          </Section>
        </div>

        {/* Sidebar */}
        <div className="space-y-6">
          {upgradePanel}

          <Section title="Workload health" icon={<Boxes size={14} />}>
            {w ? (
              <div className="space-y-3">
                <HealthRow label="Deployments" ready={w.deployments_ready} total={w.deployments} />
                <HealthRow label="StatefulSets" ready={w.statefulsets_ready} total={w.statefulsets} />
                <HealthRow label="DaemonSets" ready={w.daemonsets_ready} total={w.daemonsets} />
                <div className="flex items-center justify-between border-t border-white/5 pt-3 text-xs">
                  <span className="text-slate-400">Services</span>
                  <span className="tabular-nums text-slate-200">{w.services}</span>
                </div>
              </div>
            ) : <p className="text-xs text-slate-500">—</p>}
          </Section>

          <Section title="Unhealthy pods" icon={<AlertTriangle size={14} />} padded={false}
            right={<span className="text-[11px] text-slate-500">{info.problem_pods?.length ?? 0}</span>}>
            {(info.problem_pods ?? []).length === 0 ? (
              <p className="flex items-center gap-2 px-5 py-4 text-xs text-slate-400"><CheckCircle2 size={14} className="text-emerald-400" /> All pods healthy</p>
            ) : (
              <div className="divide-y divide-white/[0.04]">
                {info.problem_pods!.slice(0, 6).map(p => (
                  <div key={`${p.namespace}/${p.name}`} className="px-5 py-2.5">
                    <p className="truncate font-mono text-xs text-slate-200" title={p.name}>{p.name}</p>
                    <p className="mt-0.5 text-[11px] text-slate-500">
                      <span className="text-amber-400">{p.reason}</span> · {p.namespace}{p.restarts ? ` · ${p.restarts} restarts` : ''}
                    </p>
                  </div>
                ))}
              </div>
            )}
          </Section>

          <Section title="Top namespaces" icon={<Layers size={14} />} padded={false}
            right={<button className="text-xs text-sky-400 hover:text-sky-300" onClick={() => onTab('workloads')}>All →</button>}>
            <div className="divide-y divide-white/[0.04]">
              {(info.namespaces ?? []).slice(0, 6).map(ns => (
                <div key={ns.name} className="flex items-center justify-between px-5 py-2.5 text-xs">
                  <span className="font-mono text-slate-300">{ns.name}</span>
                  <span className="tabular-nums text-slate-500">{ns.pod_count} pods</span>
                </div>
              ))}
            </div>
          </Section>
        </div>
      </div>
    </div>
  )
}

function NodeCard({ n }: { n: NodeInfo }) {
  const conds = [n.memory_pressure && 'MemoryPressure', n.disk_pressure && 'DiskPressure', n.pid_pressure && 'PIDPressure'].filter(Boolean) as string[]
  return (
    <div className="rounded-xl border border-[#1f2937] bg-[#0b1320] p-4">
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <p className="truncate font-mono text-sm text-white" title={n.name}>{n.name}</p>
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            {n.roles.map(r => <RoleBadge key={r} role={r} />)}
            {n.unschedulable && <span className="rounded border border-amber-500/30 bg-amber-500/10 px-1.5 text-[10px] text-amber-300">cordoned</span>}
          </div>
        </div>
        <NodeStatus status={n.status} />
      </div>
      <div className="mt-4 space-y-3">
        <Meter compact label="CPU" usage={n.cpu_usage} requests={n.cpu_requests} total={n.cpu_allocatable} format={fmtCPU} />
        <Meter compact label="Memory" usage={n.memory_usage} requests={n.memory_requests} total={n.memory_allocatable} format={fmtBytes} />
        <Meter compact label="Pods" usage={n.pod_count} requests={0} total={n.pod_capacity} format={(x) => String(Math.round(x))} />
      </div>
      <div className="mt-3 flex flex-wrap gap-x-3 gap-y-1 border-t border-white/5 pt-3 text-[11px] text-slate-500">
        <span className="font-mono">{n.version}</span>
        <span>{n.internal_ip}</span>
        <span>{n.architecture}</span>
        {conds.map(c => <span key={c} className="text-red-400">{c}</span>)}
      </div>
    </div>
  )
}

function RoleBadge({ role }: { role: string }) {
  const cp = role === 'control-plane' || role === 'master' || role === 'etcd'
  return (
    <span className={`rounded border px-1.5 text-[10px] ${cp ? 'border-sky-500/30 bg-sky-500/10 text-sky-300' : 'border-white/10 bg-white/[0.03] text-slate-400'}`}>
      {role}
    </span>
  )
}

function NodeStatus({ status }: { status: string }) {
  return status === 'Ready'
    ? <span className="inline-flex flex-shrink-0 items-center gap-1 text-xs text-emerald-400"><CheckCircle2 size={12} /> Ready</span>
    : <span className="inline-flex flex-shrink-0 items-center gap-1 text-xs text-red-400"><XCircle size={12} /> {status}</span>
}

function HealthRow({ label, ready, total }: { label: string; ready: number; total: number }) {
  const ok = ready === total
  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between text-xs">
        <span className="text-slate-400">{label}</span>
        <span className="tabular-nums">
          <span className={ok ? 'text-slate-200' : 'text-amber-400'}>{ready}</span>
          <span className="text-slate-500">/{total} ready</span>
        </span>
      </div>
      <div className="h-1.5 rounded-full" style={{ background: TRACK }}>
        <div className="h-full rounded-full" style={{ width: `${pct(ready, total || 1)}%`, background: ok ? STATUS.good : STATUS.warning }} />
      </div>
    </div>
  )
}

function Section({ title, icon, right, children, padded = true }: {
  title: string; icon?: React.ReactNode; right?: React.ReactNode; children: React.ReactNode; padded?: boolean
}) {
  return (
    <section className="rounded-2xl border border-[#1f2937] bg-[#0f1723]">
      <header className="flex items-center justify-between gap-3 border-b border-white/5 px-5 py-3.5">
        <h3 className="flex items-center gap-2 text-sm font-semibold text-slate-200">
          {icon && <span className="text-slate-500">{icon}</span>}{title}
        </h3>
        {right}
      </header>
      <div className={padded ? 'p-5' : ''}>{children}</div>
    </section>
  )
}

function EventList({ events }: { events: EventSummary[] }) {
  if (events.length === 0) {
    return <p className="flex items-center gap-2 px-5 py-4 text-xs text-slate-400"><CheckCircle2 size={14} className="text-emerald-400" /> No warning events</p>
  }
  return (
    <div className="divide-y divide-white/[0.04]">
      {events.map((e, i) => (
        <div key={i} className="flex items-start gap-3 px-5 py-3">
          <span className="mt-1.5 h-1.5 w-1.5 flex-shrink-0 rounded-full" style={{ background: STATUS.warning }} />
          <div className="min-w-0 flex-1">
            <p className="text-sm text-slate-200">
              {e.reason}
              <span className="ml-2 font-mono text-[11px] text-slate-500">{e.kind}/{e.object}{e.namespace ? ` · ${e.namespace}` : ''}</span>
            </p>
            <p className="mt-0.5 line-clamp-2 text-xs text-slate-400">{e.message}</p>
          </div>
          <div className="flex-shrink-0 text-right text-[11px] text-slate-500">
            <p>{relativeTime(e.last_seen)}</p>
            {e.count > 1 && <p className="tabular-nums">×{e.count}</p>}
          </div>
        </div>
      ))}
    </div>
  )
}

// ── Nodes tab ────────────────────────────────────────────────────────────────

function NodesTab({ info }: { info?: ClusterInfo }) {
  if (!info) return <div className="py-20 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
  return (
    <div className="overflow-x-auto rounded-2xl border border-[#1f2937] bg-[#0f1723]">
      <table className="w-full text-sm">
        <thead>
          <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
            <th className="px-5 py-3 font-medium">Node</th>
            <th className="px-3 py-3 font-medium">Status</th>
            <th className="w-36 px-3 py-3 font-medium">CPU</th>
            <th className="w-36 px-3 py-3 font-medium">Memory</th>
            <th className="px-3 py-3 font-medium">Pods</th>
            <th className="px-3 py-3 font-medium">Version</th>
            <th className="px-3 py-3 font-medium">System</th>
            <th className="px-3 py-3 font-medium">Taints</th>
            <th className="px-5 py-3 font-medium">Age</th>
          </tr>
        </thead>
        <tbody>
          {info.nodes.map(n => (
            <tr key={n.name} className="border-b border-white/[0.04] align-top last:border-0 hover:bg-white/[0.02]">
              <td className="px-5 py-3.5">
                <p className="font-mono text-xs text-white">{n.name}</p>
                <div className="mt-1 flex flex-wrap gap-1">{n.roles.map(r => <RoleBadge key={r} role={r} />)}</div>
                <p className="mt-1 font-mono text-[11px] text-slate-500">{n.internal_ip}</p>
              </td>
              <td className="px-3 py-3.5">
                <NodeStatus status={n.status} />
                <div className="mt-1 space-y-0.5 text-[11px]">
                  {n.unschedulable && <p className="text-amber-400">SchedulingDisabled</p>}
                  {n.memory_pressure && <p className="text-red-400">MemoryPressure</p>}
                  {n.disk_pressure && <p className="text-red-400">DiskPressure</p>}
                  {n.pid_pressure && <p className="text-red-400">PIDPressure</p>}
                </div>
              </td>
              <td className="px-3 py-3.5">
                <Meter compact label={fmtCPU(n.cpu_allocatable)} usage={n.cpu_usage} requests={n.cpu_requests} total={n.cpu_allocatable} format={fmtCPU} />
                <p className="mt-1 text-[10px] text-slate-500">req {fmtCPU(n.cpu_requests)}</p>
              </td>
              <td className="px-3 py-3.5">
                <Meter compact label={fmtBytes(n.memory_allocatable)} usage={n.memory_usage} requests={n.memory_requests} total={n.memory_allocatable} format={fmtBytes} />
                <p className="mt-1 text-[10px] text-slate-500">req {fmtBytes(n.memory_requests)}</p>
              </td>
              <td className="px-3 py-3.5 tabular-nums text-xs text-slate-300">{n.pod_count}<span className="text-slate-500">/{n.pod_capacity}</span></td>
              <td className="px-3 py-3.5 font-mono text-xs text-slate-300">{n.version}</td>
              <td className="px-3 py-3.5 text-[11px] leading-relaxed text-slate-400">
                <p>{n.os_image}</p>
                <p className="font-mono text-slate-500">{n.kernel_version} · {n.architecture}</p>
                <p className="font-mono text-slate-500">{n.container_runtime}</p>
              </td>
              <td className="px-3 py-3.5">
                {n.taints.length === 0 ? <span className="text-[11px] text-slate-600">none</span> : (
                  <div className="space-y-1">{n.taints.map(t => <p key={t} className="max-w-[14rem] truncate font-mono text-[10px] text-slate-400" title={t}>{t}</p>)}</div>
                )}
              </td>
              <td className="px-5 py-3.5 text-xs text-slate-400">{age(n.created_at)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {!info.metrics_available && (
        <p className="border-t border-white/5 px-5 py-3 text-[11px] text-slate-500">
          metrics-server is not installed, so bars show scheduled requests instead of live usage.
        </p>
      )}
    </div>
  )
}

// ── Workloads tab ────────────────────────────────────────────────────────────

function WorkloadsTab({ info }: { info?: ClusterInfo }) {
  if (!info) return <div className="py-20 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
  const w = info.workloads
  const nss = info.namespaces ?? []
  const maxPods = Math.max(1, ...nss.map(n => n.pod_count))
  return (
    <div className="space-y-6">
      {w && (
        <div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
          <StatTile label="Deployments" value={<>{w.deployments_ready}<span className="text-lg text-slate-500">/{w.deployments}</span></>} sub="available" tone={w.deployments_ready === w.deployments ? 'good' : 'warning'} icon={<Boxes size={15} />} />
          <StatTile label="StatefulSets" value={<>{w.statefulsets_ready}<span className="text-lg text-slate-500">/{w.statefulsets}</span></>} sub="ready" tone={w.statefulsets_ready === w.statefulsets ? 'good' : 'warning'} icon={<Database size={15} />} />
          <StatTile label="DaemonSets" value={<>{w.daemonsets_ready}<span className="text-lg text-slate-500">/{w.daemonsets}</span></>} sub="fully scheduled" tone={w.daemonsets_ready === w.daemonsets ? 'good' : 'warning'} icon={<Server size={15} />} />
          <StatTile label="Services" value={w.services} sub={`${info.namespace_count} namespaces`} icon={<Globe size={15} />} />
        </div>
      )}

      <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-2">
        <Section title="Namespaces" icon={<Layers size={14} />} padded={false}>
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                <th className="px-5 py-2.5 font-medium">Namespace</th>
                <th className="w-1/3 px-3 py-2.5 font-medium">Pods</th>
                <th className="px-3 py-2.5 text-right font-medium">CPU req</th>
                <th className="px-5 py-2.5 text-right font-medium">Mem req</th>
              </tr>
            </thead>
            <tbody>
              {nss.map(ns => (
                <tr key={ns.name} className="border-b border-white/[0.04] last:border-0 hover:bg-white/[0.02]">
                  <td className="px-5 py-2.5 font-mono text-xs text-slate-200">
                    {ns.name}
                    {ns.status !== 'Active' && <span className="ml-2 text-[10px] text-amber-400">{ns.status}</span>}
                  </td>
                  <td className="px-3 py-2.5">
                    <div className="flex items-center gap-2">
                      <div className="h-1.5 flex-1 rounded-full" style={{ background: TRACK }}>
                        <div className="h-full rounded-full bg-[#338ced]" style={{ width: `${(ns.pod_count / maxPods) * 100}%` }} />
                      </div>
                      <span className="w-6 text-right text-xs tabular-nums text-slate-300">{ns.pod_count}</span>
                    </div>
                  </td>
                  <td className="px-3 py-2.5 text-right font-mono text-xs text-slate-400">{ns.cpu_requests ? fmtCPU(ns.cpu_requests) : '—'}</td>
                  <td className="px-5 py-2.5 text-right font-mono text-xs text-slate-400">{ns.memory_requests ? fmtBytes(ns.memory_requests) : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Section>

        <div className="space-y-6">
          <Section title="Unhealthy pods" icon={<AlertTriangle size={14} />} padded={false}
            right={<span className="text-[11px] text-slate-500">{info.problem_pods?.length ?? 0}</span>}>
            {(info.problem_pods ?? []).length === 0 ? (
              <p className="flex items-center gap-2 px-5 py-4 text-xs text-slate-400"><CheckCircle2 size={14} className="text-emerald-400" /> All pods are running normally</p>
            ) : (
              <table className="w-full text-xs">
                <tbody>
                  {info.problem_pods!.map(p => (
                    <tr key={`${p.namespace}/${p.name}`} className="border-b border-white/[0.04] last:border-0">
                      <td className="px-5 py-2.5">
                        <p className="font-mono text-slate-200">{p.name}</p>
                        <p className="text-[11px] text-slate-500">{p.namespace}{p.node ? ` · ${p.node}` : ''}</p>
                      </td>
                      <td className="px-3 py-2.5 text-amber-400">{p.reason}</td>
                      <td className="px-5 py-2.5 text-right tabular-nums text-slate-400">{p.restarts} restarts</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Section>

          <Section title="Warning events" icon={<AlertTriangle size={14} />} padded={false}
            right={<span className="text-[11px] text-slate-500">{info.events?.length ?? 0} most recent</span>}>
            <EventList events={info.events ?? []} />
          </Section>
        </div>
      </div>
    </div>
  )
}
