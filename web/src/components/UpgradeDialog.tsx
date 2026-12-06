import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { createUpgrade, getClusterLive, getClusterVersions, getUpgradeOptionDefaults, previewUpgradeManifests } from '../api/client'
import type { Cluster, UpgradeOptions } from '../api/types'
import { distroMeta, methodMeta } from '../api/distro'
import { parseMinor } from '../api/version'
import { OptionsEditor } from './OptionsEditor'
import { DistroBadge } from './viz'
import { ALL_FIELDS, changedPaths, getPath, setPath, type Method } from './upgradeOptionsSchema'
import { AlertTriangle, ArrowRight, Info, Loader2, Play, X } from 'lucide-react'

const storeKey = (clusterId: string) => `kubetide-upgrade-options:${clusterId}`

export function UpgradeDialog({ cluster: listed, initialTarget, onClose }: { cluster: Cluster; initialTarget?: string; onClose: () => void }) {
  const qc = useQueryClient()
  // Deciding an upgrade must not rely on the background inventory: read the cluster live.
  const { data: live, isFetching: liveLoading, error: liveError } = useQuery({
    queryKey: ['cluster-live', listed.id],
    queryFn: () => getClusterLive(listed.id),
    staleTime: 0,
    gcTime: 0,
  })
  const cluster = live ?? listed
  const versionChanged = !!live && live.current_version !== listed.current_version
  const navigate = useNavigate()
  const [strategy, setStrategy] = useState<'rolling' | 'canary'>('rolling')
  const [target, setTarget] = useState(initialTarget ?? '')
  const [opts, setOpts] = useState<UpgradeOptions | null>(null)
  const [restored, setRestored] = useState(false)
  const [valid, setValid] = useState(true)
  const [error, setError] = useState('')
  const prevDefaults = useRef<UpgradeOptions | null>(null)

  const method = (cluster.upgrade_method || 'suc') as Method
  const mm = methodMeta(method)
  const dm = distroMeta(cluster.distro)

  const { data: defaultsResp } = useQuery({
    queryKey: ['upgrade-option-defaults', cluster.id, strategy],
    queryFn: () => getUpgradeOptionDefaults(cluster.id, strategy),
  })
  const defaults = defaultsResp?.options ?? null

  // first load: restore the last settings used on this cluster; strategy switch: move untouched values along
  useEffect(() => {
    if (!defaults) return
    setOpts(cur => {
      const prev = prevDefaults.current
      prevDefaults.current = defaults
      if (!cur) {
        try {
          const saved = localStorage.getItem(storeKey(cluster.id))
          // only the fields the user deliberately changed are stored ({path: value}), so
          // strategy-derived values like agent_concurrency follow the strategy picked now
          const diff = saved ? JSON.parse(saved) : null
          if (diff && !('agent_concurrency' in diff && 'drain' in diff && 'cordon' in diff)) {
            const paths = Object.keys(diff).filter(p => ALL_FIELDS.some(f => f.path === p))
            if (paths.length) {
              setRestored(true)
              return paths.reduce((o, p) => setPath(o, p, diff[p]), defaults)
            }
          }
        } catch { /* ignore */ }
        return defaults
      }
      if (prev && cur.agent_concurrency === prev.agent_concurrency) return { ...cur, agent_concurrency: defaults.agent_concurrency }
      return cur
    })
  }, [defaults, cluster.id])

  const { data: versions = [], isFetching: versionsLoading } = useQuery({
    queryKey: ['cluster-versions', cluster.id],
    queryFn: () => getClusterVersions(cluster.id),
    staleTime: 60_000,
  })
  const curMinor = parseMinor(cluster.current_version)
  const maxHop = opts?.allow_minor_skip && method === 'suc' ? 99 : 1
  const candidates = useMemo(() => versions.filter(v => {
    const m = parseMinor(v)
    return m >= curMinor && m - curMinor <= maxHop && v !== cluster.current_version && !/-(rc|alpha|beta)/.test(v)
  }), [versions, curMinor, maxHop, cluster.current_version])
  // the live read found another version than the list showed: drop a target picked for the old one
  useEffect(() => { if (versionChanged) setTarget('') }, [versionChanged])
  useEffect(() => {
    if (!target && candidates.length) setTarget(candidates[0])
  }, [candidates, target])
  const hop = target ? parseMinor(target) - curMinor : 0

  const loadPreview = useCallback(
    () => previewUpgradeManifests({ cluster_id: cluster.id, strategy, target_version: target, options: opts! }).then(r => r.yaml),
    [cluster.id, strategy, target, opts],
  )

  const create = useMutation({
    mutationFn: () => createUpgrade({ cluster_id: cluster.id, strategy, target_version: target, options: opts! }),
    onSuccess: job => {
      try {
        const changed = defaults ? changedPaths(opts!, defaults, method).filter(p => p !== 'agent_concurrency') : []
        if (changed.length) localStorage.setItem(storeKey(cluster.id), JSON.stringify(Object.fromEntries(changed.map(p => [p, getPath(opts, p)]))))
        else localStorage.removeItem(storeKey(cluster.id))
      } catch { /* ignore */ }
      qc.invalidateQueries({ queryKey: ['upgrades'] })
      navigate(`/upgrades/${job.id}`)
    },
    onError: (err: any) => setError(err.response?.data?.error ?? 'Failed to create upgrade'),
  })

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-6 backdrop-blur-sm" onMouseDown={e => { if (e.target === e.currentTarget) onClose() }}>
      <div className="flex h-[min(900px,92vh)] w-full max-w-[1200px] flex-col overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0d141f] shadow-2xl shadow-black/60">
        {/* header */}
        <div className="flex items-center justify-between border-b border-white/5 px-6 py-4">
          <div className="flex items-center gap-3">
            <h2 className="text-lg font-semibold text-white">Upgrade {cluster.name}</h2>
            <DistroBadge distro={cluster.distro} size="md" />
            <span className="rounded-md bg-white/5 px-2 py-1 text-[11px] text-slate-400">via {mm.label}</span>
          </div>
          <button onClick={onClose} className="rounded-md p-1.5 text-slate-500 hover:bg-white/5 hover:text-white"><X size={16} /></button>
        </div>

        <div className="flex min-h-0 flex-1">
          {/* left: what */}
          <aside className="w-80 shrink-0 space-y-6 overflow-y-auto border-r border-white/5 p-6">
            <div>
              <p className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-slate-400">Target version</p>
              <div className="mb-2 flex items-center gap-2 font-mono text-sm">
                <span className="text-slate-400">{cluster.current_version}</span>
                <ArrowRight size={12} className="text-slate-600" />
                <span className="text-white">{target || '…'}</span>
              </div>
              {liveLoading && !live && (
                <p className="mb-2 flex items-center gap-1.5 text-[11px] text-slate-500"><Loader2 size={11} className="animate-spin" /> Reading the cluster's current state…</p>
              )}
              {liveError && <p className="mb-2 text-[11px] text-red-300">Could not read the cluster live — it may be unreachable.</p>}
              {versionChanged && (
                <p className="mb-2 rounded-md border border-amber-500/30 bg-amber-500/5 p-2 text-[11px] text-amber-200">
                  The cluster is now on {live!.current_version} (the list showed {listed.current_version}). Targets were updated.
                </p>
              )}
              {versionsLoading ? (
                <div className="flex h-9 items-center gap-2 text-xs text-slate-500"><Loader2 size={12} className="animate-spin" /> Fetching {dm.label} releases…</div>
              ) : candidates.length ? (
                <select value={target} onChange={e => setTarget(e.target.value)}
                  className="h-9 w-full rounded-lg border border-[#253041] bg-[#0b1220] px-2.5 font-mono text-xs text-slate-100 focus:border-sky-500/60 focus:outline-none">
                  {candidates.map(v => <option key={v} value={v}>{v}{v === cluster.latest_stable ? '  (stable)' : ''}</option>)}
                </select>
              ) : (
                <>
                  <input value={target} onChange={e => setTarget(e.target.value)} placeholder={dm.versionExample}
                    className="h-9 w-full rounded-lg border border-[#253041] bg-[#0b1220] px-2.5 font-mono text-xs text-slate-100 focus:outline-none" />
                  <p className="mt-1.5 text-[11px] text-amber-300/80">No v1.{curMinor + 1} release found in the {dm.label} release list — type the exact version.</p>
                </>
              )}
              <p className="mt-2 text-[11px] leading-relaxed text-slate-500">
                {maxHop === 1
                  ? <>One minor version per job (Kubernetes version-skew policy). For bigger jumps use the <span className="text-slate-300">Upgrade path</span> tab.</>
                  : <span className="text-amber-300/80">Minor skipping is enabled — {hop > 1 ? `this jumps ${hop} minors at once.` : 'pick any newer release.'}</span>}
              </p>
            </div>

            <div>
              <p className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-slate-400">Strategy</p>
              <div className="space-y-2">
                {(['rolling', 'canary'] as const).map(s => (
                  <button key={s} type="button" onClick={() => setStrategy(s)}
                    className={`w-full rounded-xl border p-3 text-left transition-colors ${
                      strategy === s ? 'border-sky-500/60 bg-sky-500/10' : 'border-[#253041] bg-black/10 hover:border-[#374151]'}`}>
                    <p className={`text-sm font-medium capitalize ${strategy === s ? 'text-sky-200' : 'text-slate-200'}`}>{s}</p>
                    <p className="mt-0.5 text-[11px] text-slate-500">
                      {s === 'rolling' ? 'Workers 2 at a time — faster.' : 'Workers 1 at a time — stop early if the first one breaks.'}
                    </p>
                  </button>
                ))}
              </div>
              <p className="mt-2 text-[11px] text-slate-600">Strategy only sets the default worker concurrency; you can fine-tune it on the right.</p>
            </div>

            <div className="rounded-xl border border-white/5 bg-black/20 p-3 text-[11px] leading-relaxed text-slate-400">
              <p className="mb-1 flex items-center gap-1 text-slate-200"><Info size={12} /> How it runs</p>
              {mm.desc}. Control-plane nodes go first; a node only counts as done when its kubelet reports {target || 'the target'} and is Ready.
              The job waits for approval before anything changes.
            </div>
          </aside>

          {/* right: how */}
          <main className="flex min-w-0 flex-1 flex-col overflow-y-auto p-6">
            <div className="mb-4 flex items-start justify-between gap-4">
              <div>
                <h3 className="text-sm font-semibold text-white">Upgrade settings</h3>
                <p className="text-xs text-slate-500">Hover <Info size={11} className="inline -mt-0.5" /> next to any setting to see what it does, its default and where it ends up.</p>
              </div>
            </div>
            {restored && (
              <div className="mb-4 flex items-center justify-between rounded-lg border border-sky-500/20 bg-sky-500/5 px-3 py-2 text-xs text-sky-200">
                Loaded the settings used for the last upgrade of this cluster.
                <button className="text-sky-300 hover:underline" onClick={() => { setOpts(defaults); setRestored(false); localStorage.removeItem(storeKey(cluster.id)) }}>
                  Use defaults
                </button>
              </div>
            )}
            {opts && defaults ? (
              <OptionsEditor method={method} value={opts} defaults={defaults} onChange={setOpts} onValidity={setValid}
                loadPreview={target ? loadPreview : undefined} previewKey={[cluster.id, strategy, target, JSON.stringify(opts)]} />
            ) : (
              <div className="flex flex-1 items-center justify-center text-slate-600"><Loader2 className="animate-spin" /></div>
            )}
          </main>
        </div>

        {/* footer */}
        <div className="flex items-center gap-4 border-t border-white/5 bg-black/20 px-6 py-3.5">
          {error ? (
            <p className="flex min-w-0 items-center gap-1.5 text-xs text-red-300"><AlertTriangle size={13} className="shrink-0" /> <span className="truncate" title={error}>{error}</span></p>
          ) : (
            <p className="text-xs text-slate-500">Pre-flight checks run when the job is created. Nothing touches the cluster until it is approved.</p>
          )}
          <div className="ml-auto flex items-center gap-2">
            <button onClick={onClose} className="btn-secondary btn-sm">Cancel</button>
            <button onClick={() => { setError(''); create.mutate() }} disabled={!live || !target || !opts || !valid || create.isPending} className="btn-primary btn-sm disabled:opacity-50">
              {create.isPending ? <Loader2 size={13} className="animate-spin" /> : <Play size={13} />}
              {create.isPending ? 'Running pre-flight…' : 'Create upgrade job'}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
