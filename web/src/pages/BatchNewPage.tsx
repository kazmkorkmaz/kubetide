import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createBatch, getBatchSuggestions, getBatchSuggestionsLive, getUpgradeOptionDefaults, previewUpgradeManifests } from '../api/client'
import { Layout } from '../components/Layout'
import { OptionsEditor } from '../components/OptionsEditor'
import { DistroBadge, relativeTime } from '../components/viz'
import { shortVersion } from '../api/distro'
import type { ClusterSuggestion, UpgradeOptions } from '../api/types'
import { AlertTriangle, ArrowLeft, ArrowRight, ChevronDown, Info, Layers, Loader2, Play, RefreshCw, SlidersHorizontal, Wand2 } from 'lucide-react'

interface Row {
  selected: boolean
  wave: number
  target: string
}

const MAX_WAVES = 10

/** dev/test → 1, staging/qa → 2, everything else → 3 (prod last). */
function guessWave(name: string) {
  const n = name.toLowerCase()
  if (/(^|[-_.])(dev|test|sandbox|lab|local)/.test(n) || n.includes('dev')) return 1
  if (/(stag|qa|uat|preprod|pre-prod)/.test(n)) return 2
  return 3
}

export function BatchNewPage() {
  const navigate = useNavigate()
  const location = useLocation()
  // waves handed over from the intelligence page's rollout plan
  const planned = (location.state as { waves?: string[][] } | null)?.waves
  const qc = useQueryClient()
  const [name, setName] = useState(planned ? 'Suggested rollout' : '')
  const [strategy, setStrategy] = useState<'rolling' | 'canary'>('rolling')
  const [stopOnFailure, setStopOnFailure] = useState(true)
  const [waveApproval, setWaveApproval] = useState<'auto' | 'manual'>('manual')
  const [maxParallel, setMaxParallel] = useState(0) // 0 = whole wave at once
  const [rows, setRows] = useState<Record<string, Row>>({})
  const [showOpts, setShowOpts] = useState(false)
  const [opts, setOpts] = useState<UpgradeOptions | null>(null)
  const [valid, setValid] = useState(true)
  const [error, setError] = useState('')
  const [itemErrors, setItemErrors] = useState<Record<string, string>>({})

  const { data: clusters = [], isLoading } = useQuery({ queryKey: ['batch-suggest'], queryFn: getBatchSuggestions, staleTime: 30_000 })
  const liveRefresh = useMutation({
    mutationFn: getBatchSuggestionsLive,
    onSuccess: data => { qc.setQueryData(['batch-suggest'], data); setRows({}) },
  })
  const oldest = clusters.map(c => c.observed_at).filter(Boolean).sort()[0]
  const eligible = (c: ClusterSuggestion) => c.supported && !c.busy && (c.candidates.length > 0 || !!c.versions_error)

  // initial rows: eligible clusters behind on version are pre-selected, waves guessed from names
  useEffect(() => {
    if (!clusters.length) return
    setRows(cur => {
      if (Object.keys(cur).length) return cur
      const next: Record<string, Row> = {}
      const plannedWave = new Map<string, number>()
      planned?.forEach((ids, i) => ids.forEach(id => plannedWave.set(id, i + 1)))
      for (const c of clusters) {
        const pw = plannedWave.get(c.cluster_id)
        next[c.cluster_id] = planned
          ? { selected: !!pw && eligible(c), wave: pw ?? guessWave(c.name), target: c.suggested }
          : { selected: eligible(c), wave: guessWave(c.name), target: c.suggested }
      }
      return compactWaves(next)
    })
  }, [clusters])

  const selected = clusters.filter(c => rows[c.cluster_id]?.selected)
  const firstId = selected[0]?.cluster_id ?? clusters.find(eligible)?.cluster_id

  const { data: defaultsResp } = useQuery({
    queryKey: ['upgrade-option-defaults', firstId, strategy],
    queryFn: () => getUpgradeOptionDefaults(firstId!, strategy),
    enabled: !!firstId,
  })
  const defaults = defaultsResp?.options ?? null
  useEffect(() => { if (defaults) setOpts(o => o ?? defaults) }, [defaults])

  const waves = useMemo(() => {
    const m = new Map<number, ClusterSuggestion[]>()
    for (const c of selected) {
      const w = rows[c.cluster_id].wave
      m.set(w, [...(m.get(w) ?? []), c])
    }
    return [...m.entries()].sort((a, b) => a[0] - b[0])
  }, [selected, rows])

  const set = (id: string, patch: Partial<Row>) => setRows(r => ({ ...r, [id]: { ...r[id], ...patch } }))

  const loadPreview = useCallback(() => {
    const c = selected[0]
    if (!c || !opts) return Promise.resolve('# select a cluster to preview its plans')
    return previewUpgradeManifests({ cluster_id: c.cluster_id, strategy, target_version: rows[c.cluster_id].target, options: opts })
      .then(r => `# preview for ${c.name} — every cluster gets the same settings\n${r.yaml}`)
  }, [selected, opts, strategy, rows])

  const create = useMutation({
    mutationFn: () => createBatch({
      name, strategy, options: opts ?? undefined, stop_on_failure: stopOnFailure, wave_approval: waveApproval, max_parallel: maxParallel,
      items: selected.map(c => ({ cluster_id: c.cluster_id, wave: rows[c.cluster_id].wave, target_version: rows[c.cluster_id].target })),
    }),
    onSuccess: b => { qc.invalidateQueries({ queryKey: ['batches'] }); navigate(`/batches/${b.id}`) },
    onError: (err: any) => {
      setError(err.response?.data?.error ?? 'Failed to create batch')
      const ie: Record<string, string> = {}
      for (const e of err.response?.data?.item_errors ?? []) ie[e.cluster_id] = e.error
      setItemErrors(ie)
    },
  })

  const missingTarget = selected.some(c => !rows[c.cluster_id].target)
  const canSubmit = selected.length > 0 && !missingTarget && valid && !!opts && !create.isPending

  return (
    <Layout>
      <div className="mx-auto max-w-[1400px] space-y-6 p-8">
        <div>
          <Link to="/batches" className="inline-flex items-center gap-1 text-xs text-slate-500 hover:text-slate-300"><ArrowLeft size={12} /> Batch upgrades</Link>
          <h1 className="mt-2 text-2xl font-semibold tracking-tight text-white">New batch upgrade</h1>
          <p className="mt-1 text-sm text-slate-500">
            Pick clusters and put them into waves. All clusters of a wave upgrade in parallel; the next wave starts only when the previous one finished and passed its health check.
          </p>
        </div>

        <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-3">
          {/* clusters */}
          <section className="min-w-0 overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723] xl:col-span-2">
            <header className="flex flex-wrap items-center justify-between gap-3 border-b border-white/5 px-5 py-3.5">
              <h3 className="text-sm font-semibold text-slate-200">
                Clusters <span className="ml-1 text-xs font-normal text-slate-500">{selected.length} selected{oldest ? ` · versions read ${relativeTime(oldest)}` : ''}</span>
              </h3>
              <div className="flex gap-2">
                <button className="btn-ghost btn-xs" disabled={liveRefresh.isPending} onClick={() => liveRefresh.mutate()} title="Read every cluster live now">
                  <RefreshCw size={12} className={liveRefresh.isPending ? 'animate-spin' : ''} /> Refresh
                </button>
                <button className="btn-ghost btn-xs" onClick={() => setRows(r => compactWaves(Object.fromEntries(clusters.map(c => [c.cluster_id, { ...r[c.cluster_id], wave: guessWave(c.name) }]))))}>
                  <Wand2 size={12} /> Waves by environment
                </button>
                <button className="btn-ghost btn-xs" onClick={() => setRows(r => Object.fromEntries(Object.entries(r).map(([k, v]) => [k, { ...v, wave: 1 }])))}>
                  All in one wave
                </button>
                <button className="btn-ghost btn-xs" onClick={() => setRows(r => {
                  let w = 0
                  return Object.fromEntries(clusters.map(c => [c.cluster_id, { ...r[c.cluster_id], wave: r[c.cluster_id]?.selected ? Math.min(++w, MAX_WAVES) : 1 }]))
                })}>
                  One per wave
                </button>
              </div>
            </header>
            {isLoading ? (
              <div className="flex items-center justify-center gap-2 py-16 text-sm text-slate-500"><Loader2 size={16} className="animate-spin" /> Reading every cluster's version…</div>
            ) : (
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                    <th className="w-10 px-5 py-2.5" />
                    <th className="px-3 py-2.5 font-medium">Cluster</th>
                    <th className="px-3 py-2.5 font-medium">Current</th>
                    <th className="px-3 py-2.5 font-medium">Target</th>
                    <th className="w-28 px-5 py-2.5 font-medium">Wave</th>
                  </tr>
                </thead>
                <tbody>
                  {clusters.map(c => {
                    const row = rows[c.cluster_id]
                    const ok = eligible(c)
                    const err = itemErrors[c.cluster_id]
                    return (
                      <tr key={c.cluster_id} className={`border-b border-white/[0.04] align-top last:border-0 ${ok ? '' : 'opacity-50'}`}>
                        <td className="px-5 py-3">
                          <input type="checkbox" disabled={!ok} checked={!!row?.selected}
                            onChange={e => set(c.cluster_id, { selected: e.target.checked })}
                            className="h-4 w-4 accent-sky-500" />
                        </td>
                        <td className="px-3 py-3">
                          <div className="flex items-center gap-2">
                            <span className="font-medium text-white">{c.name}</span>
                            <DistroBadge distro={c.distro} />
                          </div>
                          {!ok && (
                            <p className="mt-0.5 text-[11px] text-slate-500">
                              {c.reason ?? (c.candidates.length === 0 ? 'already on the latest release' : '')}
                            </p>
                          )}
                          {err && <p className="mt-1 flex items-start gap-1 text-[11px] text-red-300"><AlertTriangle size={11} className="mt-0.5 flex-shrink-0" /> {err}</p>}
                        </td>
                        <td className="px-3 py-3 font-mono text-xs text-slate-400">{c.current_version || '—'}</td>
                        <td className="px-3 py-3">
                          {ok && c.candidates.length === 0 ? (
                            <div>
                              <input value={row?.target ?? ''} disabled={!row?.selected} onChange={e => set(c.cluster_id, { target: e.target.value.trim() })}
                                placeholder={nextMinorExample(c.current_version)}
                                className="h-8 w-full max-w-[14rem] rounded-lg border border-[#253041] bg-[#0b1220] px-2 font-mono text-xs text-slate-100 focus:border-sky-500/60 focus:outline-none disabled:opacity-50" />
                              <p className="mt-1 text-[10px] text-amber-300/80" title={c.versions_error}>release list unavailable — type the exact version</p>
                            </div>
                          ) : ok ? (
                            <select value={row?.target ?? ''} disabled={!row?.selected} onChange={e => set(c.cluster_id, { target: e.target.value })}
                              className="h-8 w-full max-w-[14rem] rounded-lg border border-[#253041] bg-[#0b1220] px-2 font-mono text-xs text-slate-100 focus:border-sky-500/60 focus:outline-none disabled:opacity-50">
                              {c.candidates.map(v => <option key={v} value={v}>{v}</option>)}
                            </select>
                          ) : <span className="text-xs text-slate-600">—</span>}
                        </td>
                        <td className="px-5 py-3">
                          <select value={row?.wave ?? 1} disabled={!row?.selected} onChange={e => set(c.cluster_id, { wave: Number(e.target.value) })}
                            className="h-8 w-full rounded-lg border border-[#253041] bg-[#0b1220] px-2 text-xs text-slate-100 focus:border-sky-500/60 focus:outline-none disabled:opacity-50">
                            {Array.from({ length: MAX_WAVES }, (_, i) => i + 1).map(w => <option key={w} value={w}>Wave {w}</option>)}
                          </select>
                        </td>
                      </tr>
                    )
                  })}
                  {clusters.length === 0 && (
                    <tr><td colSpan={5} className="px-5 py-10 text-center text-sm text-slate-500">No clusters registered yet</td></tr>
                  )}
                </tbody>
              </table>
            )}
          </section>

          {/* plan + settings */}
          <div className="space-y-6 xl:sticky xl:top-6">
            <section className="space-y-4 rounded-2xl border border-[#1f2937] bg-[#0f1723] p-5">
              <div>
                <label className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wider text-slate-400">Name</label>
                <input className="input text-sm" value={name} onChange={e => setName(e.target.value)} placeholder="e.g. Q4 patch rollout" />
              </div>
              <div>
                <p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-slate-400">Strategy</p>
                <div className="grid grid-cols-2 gap-2">
                  {(['rolling', 'canary'] as const).map(s => (
                    <button key={s} onClick={() => { setStrategy(s); setOpts(null) }}
                      className={`rounded-lg border px-3 py-2 text-xs capitalize ${strategy === s ? 'border-sky-500/50 bg-sky-500/10 text-white' : 'border-[#253041] text-slate-400 hover:text-slate-200'}`}>
                      {s}
                    </button>
                  ))}
                </div>
              </div>
              <div>
                <p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-slate-400">Between waves</p>
                <div className="grid grid-cols-2 gap-2">
                  {([['manual', 'Ask me', 'pause before each next wave'], ['auto', 'Continue', 'start next wave automatically']] as const).map(([v, l, d]) => (
                    <button key={v} onClick={() => setWaveApproval(v)}
                      className={`rounded-lg border px-3 py-2 text-left ${waveApproval === v ? 'border-sky-500/50 bg-sky-500/10' : 'border-[#253041] hover:border-slate-600'}`}>
                      <p className={`text-xs ${waveApproval === v ? 'text-white' : 'text-slate-300'}`}>{l}</p>
                      <p className="text-[10px] text-slate-500">{d}</p>
                    </button>
                  ))}
                </div>
              </div>
              <div>
                <p className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-slate-400">Within a wave</p>
                <div className="flex items-center gap-2 text-xs">
                  <span className="text-slate-300">Upgrade at most</span>
                  <input type="number" min={0} max={500} value={maxParallel || ''} placeholder="all"
                    onChange={e => setMaxParallel(Math.max(0, Math.min(500, Number(e.target.value) || 0)))}
                    className="input w-20 py-1 text-xs" />
                  <span className="text-slate-300">clusters at once</span>
                </div>
                <p className="mt-1 text-[10px] text-slate-500">
                  Empty = the whole wave in parallel. A limit keeps a large wave from upgrading everything at the same moment; the next cluster starts as soon as one finishes.
                </p>
              </div>
              <label className="flex cursor-pointer items-start gap-2.5 text-xs">
                <input type="checkbox" checked={stopOnFailure} onChange={e => setStopOnFailure(e.target.checked)} className="mt-0.5 h-4 w-4 accent-sky-500" />
                <span>
                  <span className="text-slate-200">Stop on failure</span>
                  <span className="block text-[11px] text-slate-500">A failed or degraded cluster stops the rollout — later waves are not started.</span>
                </span>
              </label>
            </section>

            <section className="rounded-2xl border border-[#1f2937] bg-[#0f1723]">
              <header className="flex items-center gap-2 border-b border-white/5 px-5 py-3.5">
                <Layers size={14} className="text-slate-500" />
                <h3 className="text-sm font-semibold text-slate-200">Rollout order</h3>
              </header>
              <div className="space-y-3 px-5 py-4">
                {waves.length === 0 && <p className="text-xs text-slate-500">Select clusters to build the waves.</p>}
                {waves.map(([w, cs], i) => (
                  <div key={w}>
                    <p className="text-[11px] font-semibold uppercase tracking-wider text-slate-400">
                      Wave {i + 1} <span className="font-normal normal-case text-slate-600">· {cs.length} cluster{cs.length > 1 ? 's' : ''}{maxParallel > 0 && maxParallel < cs.length ? `, ${maxParallel} at a time` : ' in parallel'}</span>
                    </p>
                    <div className="mt-1.5 space-y-1">
                      {cs.map(c => (
                        <div key={c.cluster_id} className="flex items-center gap-2 rounded-md bg-black/20 px-2.5 py-1.5 text-xs">
                          <span className="flex-1 truncate text-slate-200">{c.name}</span>
                          <span className="font-mono text-[11px] text-slate-500">{shortVersion(c.current_version)}</span>
                          <ArrowRight size={10} className="text-slate-600" />
                          <span className="font-mono text-[11px] text-white">{shortVersion(rows[c.cluster_id].target)}</span>
                        </div>
                      ))}
                    </div>
                    {i < waves.length - 1 && (
                      <p className="mt-2 text-center text-[10px] text-slate-600">
                        ↓ {waveApproval === 'manual' ? 'pause for your OK' : 'continues automatically'}{stopOnFailure ? ' · only if all succeeded' : ''}
                      </p>
                    )}
                  </div>
                ))}
              </div>
            </section>

            {error && (
              <div className="flex items-start gap-2 rounded-xl border border-red-900/60 bg-red-950/30 p-3 text-xs text-red-300">
                <AlertTriangle size={14} className="mt-0.5 flex-shrink-0" /> {error}
              </div>
            )}
            <p className="flex items-start gap-2 text-[11px] text-slate-500">
              <Info size={12} className="mt-0.5 flex-shrink-0" />
              Versions shown here come from the background inventory. Creating the batch re-reads every cluster live, and each cluster is checked live again (plus pre-flight) right before it starts.
            </p>
            <button className="btn-primary w-full justify-center" disabled={!canSubmit} onClick={() => { setError(''); setItemErrors({}); create.mutate() }}>
              {create.isPending ? <Loader2 size={14} className="animate-spin" /> : <Play size={14} />}
              Create batch · {selected.length} cluster{selected.length === 1 ? '' : 's'} in {waves.length} wave{waves.length === 1 ? '' : 's'}
            </button>
          </div>
        </div>

        {/* shared upgrade settings */}
        <section className="rounded-2xl border border-[#1f2937] bg-[#0f1723]">
          <header className="flex items-center justify-between border-b border-white/5 px-5 py-3.5">
            <h3 className="flex items-center gap-2 text-sm font-semibold text-slate-200"><SlidersHorizontal size={14} className="text-slate-500" /> Upgrade settings <span className="text-xs font-normal text-slate-500">applied to every cluster</span></h3>
            <button onClick={() => setShowOpts(o => !o)} className="inline-flex items-center gap-1 text-xs text-slate-400 hover:text-white">
              {showOpts ? 'Hide' : 'Show'} <ChevronDown size={12} className={showOpts ? 'rotate-180' : ''} />
            </button>
          </header>
          {showOpts && (
            <div className="p-5">
              {!opts || !defaults ? (
                <p className="text-xs text-slate-500">{firstId ? 'Loading defaults…' : 'Select a cluster first.'}</p>
              ) : (
                <OptionsEditor method="suc" value={opts} defaults={defaults} onChange={setOpts} onValidity={setValid}
                  loadPreview={loadPreview} previewKey={['batch', selected.map(c => c.cluster_id).join(','), strategy]} className="h-[560px]" />
              )}
            </div>
          )}
          {!showOpts && opts && (
            <p className="px-5 py-3 text-xs text-slate-500">
              {opts.health_check
                ? `Health validation on (${opts.health_timeout_minutes} min recovery window, ${opts.health_fail_on_regression ? 'regressions fail the cluster' : 'regressions only warn'}).`
                : 'Health validation is off.'}{' '}
              Control plane {opts.server_concurrency} at a time, workers {opts.agent_concurrency} at a time.
            </p>
          )}
        </section>
      </div>
    </Layout>
  )
}

/** v1.28.15+k3s1 → "e.g. v1.29.x+k3s1" */
function nextMinorExample(v: string) {
  const m = /^v?(\d+)\.(\d+)\.\d+(\+.*)?$/.exec(v)
  return m ? `e.g. v${m[1]}.${Number(m[2]) + 1}.x${m[3] ?? ''}` : 'v1.x.y+k3s1'
}

/** Renumber waves so the selected clusters use 1..n without gaps. */
function compactWaves(rows: Record<string, Row>): Record<string, Row> {
  const used = [...new Set(Object.values(rows).filter(r => r.selected).map(r => r.wave))].sort((a, b) => a - b)
  const map = new Map(used.map((w, i) => [w, i + 1]))
  return Object.fromEntries(Object.entries(rows).map(([k, r]) => [k, { ...r, wave: map.get(r.wave) ?? r.wave }]))
}
