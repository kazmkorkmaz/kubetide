import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useQuery } from '@tanstack/react-query'
import { Document, YAMLMap, isMap, isPair, isScalar, parse } from 'yaml'
import type { Toleration, UpgradeOptions } from '../api/types'
import {
  ALL_FIELDS, type FieldDef, type Method, changedPaths, fieldsFor, getPath, isChanged, setPath, validate,
} from './upgradeOptionsSchema'
import {
  AlertTriangle, Check, Copy, FileCode2, Info, Loader2, Plus, RefreshCw, RotateCcw, SlidersHorizontal, Trash2, Eye,
} from 'lucide-react'

type View = 'form' | 'yaml' | 'preview'

interface Props {
  method: Method
  value: UpgradeOptions
  defaults: UpgradeOptions
  onChange?: (v: UpgradeOptions) => void
  readOnly?: boolean
  /** renders the manifests Kubetide will apply; called when the Preview tab is open */
  loadPreview?: () => Promise<string>
  previewKey?: unknown[]
  onValidity?: (ok: boolean) => void
  initialView?: View
  className?: string
}

export function OptionsEditor({
  method, value, defaults, onChange, readOnly, loadPreview, previewKey = [], onValidity, initialView = 'form', className = '',
}: Props) {
  const [view, setView] = useState<View>(initialView)
  const [yamlError, setYamlError] = useState('')
  const errors = useMemo(() => validate(value, method), [value, method])
  const changed = useMemo(() => changedPaths(value, defaults, method), [value, defaults, method])
  const ok = Object.keys(errors).length === 0 && !yamlError

  useEffect(() => { onValidity?.(ok) }, [ok, onValidity])

  const set = (path: string, v: unknown) => onChange?.(setPath(value, path, v))

  return (
    <div className={`flex min-h-0 flex-col ${className}`}>
      <div className="flex flex-wrap items-center gap-3 border-b border-white/5 pb-3">
        <div className="flex rounded-lg border border-[#1f2937] bg-black/20 p-0.5 text-xs">
          {([
            ['form', 'Form', SlidersHorizontal],
            ['yaml', 'YAML', FileCode2],
            ...(loadPreview ? [['preview', method === 'suc' ? 'Plan preview' : 'Pod preview', Eye]] : []),
          ] as [View, string, typeof Eye][]).map(([id, label, Icon]) => (
            <button key={id} type="button" onClick={() => setView(id)}
              className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 transition-colors ${
                view === id ? 'bg-white/10 text-white' : 'text-slate-400 hover:text-slate-200'}`}>
              <Icon size={12} /> {label}
            </button>
          ))}
        </div>
        <div className="ml-auto flex items-center gap-2 text-xs">
          {!ok && (
            <span className="inline-flex items-center gap-1 text-red-300">
              <AlertTriangle size={12} /> {yamlError ? 'YAML error' : `${Object.keys(errors).length} invalid`}
            </span>
          )}
          {changed.length > 0 ? (
            <span className="rounded-md bg-sky-500/10 px-2 py-1 text-sky-300">{changed.length} changed from defaults</span>
          ) : (
            <span className="text-slate-500">all defaults</span>
          )}
          {!readOnly && changed.length > 0 && (
            <button type="button" onClick={() => { setYamlError(''); onChange?.(defaults) }}
              className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-slate-400 hover:bg-white/5 hover:text-white">
              <RotateCcw size={11} /> Reset all
            </button>
          )}
        </div>
      </div>

      <div className="min-h-0 flex-1 pt-4">
        {view === 'form' && (
          <FormView method={method} value={value} defaults={defaults} errors={errors} set={set} readOnly={readOnly} />
        )}
        {view === 'yaml' && (
          <YamlView method={method} value={value} defaults={defaults} readOnly={readOnly}
            onChange={v => onChange?.(v)} onError={setYamlError} />
        )}
        {view === 'preview' && loadPreview && (
          <PreviewView load={loadPreview} queryKey={previewKey} disabled={!ok} method={method} />
        )}
      </div>
    </div>
  )
}

// ── Form ─────────────────────────────────────────────────────────────────────

function FormView({ method, value, defaults, errors, set, readOnly }: {
  method: Method; value: UpgradeOptions; defaults: UpgradeOptions; errors: Record<string, string>
  set: (p: string, v: unknown) => void; readOnly?: boolean
}) {
  const sections = fieldsFor(method)
  const noDrain = !value.drain_servers && !value.drain_agents
  return (
    <div className="space-y-6">
      {sections.map(sec => (
        <section key={sec.id}>
          <div className="mb-2">
            <h4 className="text-[11px] font-semibold uppercase tracking-wider text-slate-400">{sec.title}</h4>
            <p className="text-[11px] text-slate-600">{sec.desc}</p>
          </div>
          {sec.id === 'drain' && noDrain && (
            <p className="mb-2 rounded-md border border-white/5 bg-white/[0.02] px-3 py-2 text-[11px] text-slate-500">
              No nodes are drained with the current settings, so these values are not used.
            </p>
          )}
          <div className={`divide-y divide-white/[0.04] rounded-xl border border-white/5 bg-black/10 ${sec.id === 'drain' && noDrain ? 'opacity-50' : ''}`}>
            {sec.fields.map(f => (
              <FieldRow key={f.path} f={f} value={getPath(value, f.path)} def={getPath(defaults, f.path)}
                error={errors[f.path]} onChange={v => set(f.path, v)} readOnly={readOnly} />
            ))}
          </div>
        </section>
      ))}
    </div>
  )
}

function fmtDefault(f: FieldDef, v: unknown): string {
  if (f.type === 'bool') return v ? 'on' : 'off'
  if (f.type === 'tolerations') return Array.isArray(v) && v.length ? `${v.length} toleration${v.length > 1 ? 's' : ''}` : 'none'
  if (f.type === 'map') return v && Object.keys(v as object).length ? Object.entries(v as object).map(([k, x]) => `${k}=${x}`).join(', ') : 'none'
  if (v === '' || v == null) return f.placeholder ? `auto (${f.placeholder.replace(/ \(auto\)$/, '')})` : 'empty'
  return `${v}${f.unit ? ' ' + f.unit : ''}`
}

function FieldRow({ f, value, def, error, onChange, readOnly }: {
  f: FieldDef; value: unknown; def: unknown; error?: string; onChange: (v: unknown) => void; readOnly?: boolean
}) {
  const changed = isChanged(value, def)
  const wide = f.type === 'tolerations' || f.type === 'map'
  return (
    <div className={`px-4 py-3 ${wide ? '' : 'flex items-start gap-4'}`}>
      <div className={`${wide ? 'mb-2 flex items-center justify-between' : 'w-60 shrink-0 pt-1.5'}`}>
        <div className="flex items-center gap-1.5">
          <span className={`text-[13px] ${f.danger && value === true ? 'text-amber-300' : 'text-slate-200'}`}>{f.label}</span>
          <InfoTip f={f} def={def} />
          {changed && <span className="h-1.5 w-1.5 rounded-full bg-sky-400" title="changed from default" />}
        </div>
        {wide && changed && !readOnly && <ResetBtn onClick={() => onChange(def)} />}
      </div>
      <div className={`${wide ? '' : 'flex min-w-0 flex-1 items-center gap-2'}`}>
        <div className="min-w-0 flex-1">
          <Control f={f} value={value} onChange={onChange} readOnly={readOnly} />
          {error && <p className="mt-1 text-[11px] text-red-300">{error}</p>}
          {f.danger && value === true && (
            <p className="mt-1 flex items-center gap-1 text-[11px] text-amber-300/80"><AlertTriangle size={11} /> Risky — read the ⓘ before using this.</p>
          )}
        </div>
        {!wide && <div className="w-16 shrink-0 pt-1 text-right">{changed && !readOnly && <ResetBtn onClick={() => onChange(def)} />}</div>}
      </div>
    </div>
  )
}

function ResetBtn({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="inline-flex items-center gap-1 text-[11px] text-slate-500 hover:text-slate-200">
      <RotateCcw size={10} /> reset
    </button>
  )
}

const inputCls = 'h-8 w-full rounded-md border border-[#253041] bg-[#0b1220] px-2.5 text-xs text-slate-100 placeholder-slate-600 focus:border-sky-500/60 focus:outline-none disabled:opacity-60'

function Control({ f, value, onChange, readOnly }: { f: FieldDef; value: unknown; onChange: (v: unknown) => void; readOnly?: boolean }) {
  switch (f.type) {
    case 'bool':
      return (
        <button type="button" role="switch" aria-checked={!!value} disabled={readOnly} onClick={() => onChange(!value)}
          className={`relative mt-1 inline-flex h-5 w-9 items-center rounded-full transition-colors disabled:opacity-60 ${
            value ? (f.danger ? 'bg-amber-500' : 'bg-sky-500') : 'bg-slate-700'}`}>
          <span className={`inline-block h-4 w-4 rounded-full bg-white shadow transition-transform ${value ? 'translate-x-[18px]' : 'translate-x-0.5'}`} />
        </button>
      )
    case 'number':
      return (
        <div className="flex items-center gap-2">
          <input type="number" className={`${inputCls.replace('w-full', 'w-28')} font-mono`} disabled={readOnly} min={f.min} max={f.max}
            value={typeof value === 'number' && !Number.isNaN(value) ? value : ''}
            onChange={e => onChange(e.target.value === '' ? NaN : Number(e.target.value))} />
          {f.unit && <span className="text-[11px] text-slate-500">{f.unit}</span>}
          {f.path === 'drain.timeout_seconds' && typeof value === 'number' && value > 0 && (
            <span className="text-[11px] text-slate-600">= {value >= 60 ? `${Math.floor(value / 60)}m${value % 60 ? ` ${value % 60}s` : ''}` : `${value}s`}</span>
          )}
          {f.path === 'drain.timeout_seconds' && value === 0 && <span className="text-[11px] text-amber-300/80">no limit</span>}
          {f.path === 'drain.grace_period_seconds' && value === -1 && <span className="text-[11px] text-slate-600">pod default</span>}
        </div>
      )
    case 'string':
      return (
        <input className={`${inputCls} font-mono`} disabled={readOnly} placeholder={f.placeholder}
          value={(value as string) ?? ''} onChange={e => onChange(e.target.value)} />
      )
    case 'tolerations':
      return <TolerationsEditor value={(value as Toleration[]) ?? []} onChange={onChange} readOnly={readOnly} />
    case 'map':
      return <MapEditor value={(value as Record<string, string>) ?? {}} onChange={onChange} readOnly={readOnly} />
  }
}

function TolerationsEditor({ value, onChange, readOnly }: { value: Toleration[]; onChange: (v: Toleration[]) => void; readOnly?: boolean }) {
  const upd = (i: number, patch: Partial<Toleration>) => onChange(value.map((t, j) => (j === i ? { ...t, ...patch } : t)))
  return (
    <div className="space-y-1.5">
      {value.length > 0 && (
        <div className="grid grid-cols-[1fr_6.5rem_8rem_9.5rem_1.75rem] gap-1.5 px-0.5 text-[10px] uppercase tracking-wider text-slate-600">
          <span>Key</span><span>Operator</span><span>Value</span><span>Effect</span><span />
        </div>
      )}
      {value.map((t, i) => (
        <div key={i} className="grid grid-cols-[1fr_6.5rem_8rem_9.5rem_1.75rem] gap-1.5">
          <input className={`${inputCls} font-mono`} disabled={readOnly} placeholder="(any key)" value={t.key ?? ''} onChange={e => upd(i, { key: e.target.value })} />
          <select className={inputCls} disabled={readOnly} value={t.operator ?? 'Equal'}
            onChange={e => upd(i, { operator: e.target.value as Toleration['operator'], ...(e.target.value === 'Exists' ? { value: '' } : {}) })}>
            <option value="Exists">Exists</option>
            <option value="Equal">Equal</option>
          </select>
          <input className={`${inputCls} font-mono`} disabled={readOnly || t.operator === 'Exists'} placeholder={t.operator === 'Exists' ? '—' : 'value'}
            value={t.value ?? ''} onChange={e => upd(i, { value: e.target.value })} />
          <select className={inputCls} disabled={readOnly} value={t.effect ?? ''} onChange={e => upd(i, { effect: e.target.value as Toleration['effect'] })}>
            <option value="">All effects</option>
            <option value="NoSchedule">NoSchedule</option>
            <option value="PreferNoSchedule">PreferNoSchedule</option>
            <option value="NoExecute">NoExecute</option>
          </select>
          {!readOnly ? (
            <button type="button" onClick={() => onChange(value.filter((_, j) => j !== i))} className="flex items-center justify-center rounded-md text-slate-500 hover:bg-red-500/10 hover:text-red-300">
              <Trash2 size={12} />
            </button>
          ) : <span />}
        </div>
      ))}
      {value.length === 0 && <p className="text-[11px] text-slate-600">No tolerations — the upgrade pod only runs on untainted nodes.</p>}
      {!readOnly && (
        <button type="button" onClick={() => onChange([...value, { key: '', operator: 'Exists', effect: 'NoSchedule' }])}
          className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-[11px] text-sky-300 hover:bg-sky-500/10">
          <Plus size={11} /> Add toleration
        </button>
      )}
    </div>
  )
}

function MapEditor({ value, onChange, readOnly }: { value: Record<string, string>; onChange: (v: Record<string, string>) => void; readOnly?: boolean }) {
  // keep rows locally so a half-typed key doesn't collapse into another one
  const [rows, setRows] = useState<[string, string][]>(() => Object.entries(value))
  useEffect(() => {
    const cur = Object.fromEntries(rows.filter(([k]) => k))
    if (isChanged(cur, value)) setRows(Object.entries(value))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value])
  const commit = (r: [string, string][]) => { setRows(r); onChange(Object.fromEntries(r.filter(([k]) => k.trim()))) }
  return (
    <div className="space-y-1.5">
      {rows.map(([k, v], i) => (
        <div key={i} className="grid grid-cols-[1fr_auto_1fr_1.75rem] items-center gap-1.5">
          <input className={`${inputCls} font-mono`} disabled={readOnly} placeholder="label key" value={k}
            onChange={e => commit(rows.map((r, j) => (j === i ? [e.target.value, r[1]] : r)))} />
          <span className="text-xs text-slate-600">=</span>
          <input className={`${inputCls} font-mono`} disabled={readOnly} placeholder="value" value={v}
            onChange={e => commit(rows.map((r, j) => (j === i ? [r[0], e.target.value] : r)))} />
          {!readOnly ? (
            <button type="button" onClick={() => commit(rows.filter((_, j) => j !== i))} className="flex items-center justify-center rounded-md text-slate-500 hover:bg-red-500/10 hover:text-red-300">
              <Trash2 size={12} />
            </button>
          ) : <span />}
        </div>
      ))}
      {rows.length === 0 && <p className="text-[11px] text-slate-600">No extra labels — every worker is upgraded.</p>}
      {!readOnly && (
        <button type="button" onClick={() => setRows([...rows, ['', '']])}
          className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-[11px] text-sky-300 hover:bg-sky-500/10">
          <Plus size={11} /> Add label
        </button>
      )}
    </div>
  )
}

// ── Info popover (portal + fixed position so scroll containers never clip it) ─

function InfoTip({ f, def }: { f: FieldDef; def: unknown }) {
  const ref = useRef<HTMLButtonElement>(null)
  const [pos, setPos] = useState<{ x: number; y: number; up: boolean } | null>(null)
  const show = () => {
    const r = ref.current?.getBoundingClientRect()
    if (!r) return
    const up = r.bottom + 260 > window.innerHeight
    setPos({ x: Math.min(r.left - 8, window.innerWidth - 360), y: up ? r.top - 8 : r.bottom + 8, up })
  }
  return (
    <>
      <button ref={ref} type="button" aria-label={`About ${f.label}`} onMouseEnter={show} onMouseLeave={() => setPos(null)}
        onFocus={show} onBlur={() => setPos(null)} className="text-slate-500 hover:text-sky-300 focus:text-sky-300 focus:outline-none">
        <Info size={13} />
      </button>
      {pos && createPortal(
        <div role="tooltip" style={{ left: pos.x, top: pos.y, transform: pos.up ? 'translateY(-100%)' : undefined }}
          className="pointer-events-none fixed z-[100] w-[22rem] rounded-xl border border-white/10 bg-[#0b1220] p-3.5 text-xs shadow-2xl shadow-black/60">
          <p className="font-medium text-white">{f.label}</p>
          <p className="mt-1.5 leading-relaxed text-slate-300">{f.help}</p>
          {f.why && <p className="mt-2 leading-relaxed text-slate-400"><span className="text-slate-500">When to change: </span>{f.why}</p>}
          <div className="mt-3 space-y-1 border-t border-white/5 pt-2.5 text-[11px]">
            <p className="flex gap-2"><span className="w-16 shrink-0 text-slate-500">Default</span><span className="font-mono text-slate-200">{fmtDefault(f, def)}</span></p>
            {f.maps && <p className="flex gap-2"><span className="w-16 shrink-0 text-slate-500">Maps to</span><span className="font-mono text-sky-300/90">{f.maps}</span></p>}
            <p className="flex gap-2"><span className="w-16 shrink-0 text-slate-500">YAML key</span><span className="font-mono text-slate-300">{f.path}</span></p>
            <p className="flex gap-2"><span className="w-16 shrink-0 text-slate-500">Applies to</span><span className="text-slate-300">{f.methods.map(m => (m === 'suc' ? 'k3s/RKE2 (SUC)' : m)).join(', ')}</span></p>
          </div>
        </div>,
        document.body,
      )}
    </>
  )
}

// ── YAML ─────────────────────────────────────────────────────────────────────

/** wrap text into comment lines (yaml adds the leading #) */
function wrap(text: string, width: number) {
  const lines: string[] = []
  let cur = ''
  for (const w of text.split(' ')) {
    if (cur && (cur + ' ' + w).length > width) { lines.push(' ' + cur); cur = w } else cur = cur ? cur + ' ' + w : w
  }
  if (cur) lines.push(' ' + cur)
  return lines.join('\n')
}

function toYaml(value: UpgradeOptions, defaults: UpgradeOptions, method: Method): string {
  const fields = ALL_FIELDS.filter(f => f.methods.includes(method))
  let obj: any = {}
  for (const f of fields) obj = setPath(obj, f.path, getPath(value, f.path) ?? getPath(defaults, f.path))
  const doc = new Document(obj)
  const pairFor = (path: string) => {
    let node: unknown = doc.contents
    let found: any = null
    for (const k of path.split('.')) {
      if (!isMap(node)) return null
      found = (node as YAMLMap).items.find(p => isPair(p) && isScalar(p.key) && p.key.value === k)
      node = found?.value
    }
    return found
  }
  const sections = fieldsFor(method)
  for (const sec of sections) {
    sec.fields.forEach((f, i) => {
      const pair = pairFor(f.path)
      if (!pair || !isScalar(pair.key)) return
      const head = i === 0 && sec.id !== 'drain' ? ` ── ${sec.title} ──\n` : ''
      pair.key.commentBefore = head + wrap(`${f.label}: ${f.help}`, f.path.includes('.') ? 84 : 88)
      pair.key.spaceBefore = i === 0 && sec !== sections[0] && sec.id !== 'drain'
    })
  }
  // the nested "drain" map gets its own heading comment on the parent key
  const drainPair = pairFor('drain')
  if (drainPair && isScalar(drainPair.key)) {
    drainPair.key.commentBefore = ' ── Drain behaviour ── (used when a node is drained)'
    drainPair.key.spaceBefore = true
  }
  return doc.toString({ lineWidth: 0 })
}

function YamlView({ method, value, defaults, onChange, onError, readOnly }: {
  method: Method; value: UpgradeOptions; defaults: UpgradeOptions
  onChange: (v: UpgradeOptions) => void; onError: (e: string) => void; readOnly?: boolean
}) {
  const [text, setText] = useState(() => toYaml(value, defaults, method))
  const [err, setErr] = useState('')
  const lastEmitted = useRef<string>(JSON.stringify(value))

  // external change (reset, form edit) → regenerate
  useEffect(() => {
    if (JSON.stringify(value) !== lastEmitted.current) {
      setText(toYaml(value, defaults, method))
      lastEmitted.current = JSON.stringify(value)
      setErr(''); onError('')
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value])
  useEffect(() => () => onError(''), [onError])

  const edit = (t: string) => {
    setText(t)
    try {
      const parsed = parse(t) ?? {}
      if (typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('top level must be a map of settings')
      const known = new Set(ALL_FIELDS.map(f => f.path.split('.')[0]))
      const unknown = Object.keys(parsed).filter(k => !known.has(k))
      if (unknown.length) throw new Error(`unknown setting${unknown.length > 1 ? 's' : ''}: ${unknown.join(', ')}`)
      let next: UpgradeOptions = { ...value }
      for (const f of ALL_FIELDS) {
        if (!f.methods.includes(method)) continue
        const v = getPath(parsed, f.path)
        if (v !== undefined) next = setPath(next, f.path, f.type === 'map' && v === null ? {} : f.type === 'tolerations' && v === null ? [] : v)
      }
      setErr(''); onError('')
      lastEmitted.current = JSON.stringify(next)
      onChange(next)
    } catch (e: any) {
      const m = String(e?.message ?? e).split('\n')[0]
      setErr(m); onError(m)
    }
  }

  return (
    <div>
      <CodeArea value={text} onChange={readOnly ? undefined : edit} height={560} />
      <div className="mt-2 flex items-center justify-between text-[11px]">
        {err ? <span className="flex items-center gap-1 text-red-300"><AlertTriangle size={11} /> {err}</span>
          : <span className="flex items-center gap-1 text-slate-500"><Check size={11} className="text-emerald-400" /> Valid — synced with the form. Comments are regenerated, edit values only.</span>}
        <CopyBtn text={text} />
      </div>
    </div>
  )
}

// ── Preview ──────────────────────────────────────────────────────────────────

function PreviewView({ load, queryKey, disabled, method }: { load: () => Promise<string>; queryKey: unknown[]; disabled: boolean; method: Method }) {
  const q = useQuery({ queryKey: ['manifest-preview', ...queryKey], queryFn: load, enabled: !disabled, staleTime: 30_000, retry: false })
  if (disabled) return <p className="py-10 text-center text-xs text-slate-500">Fix the invalid settings to render a preview.</p>
  return (
    <div>
      <div className="mb-2 flex items-center justify-between text-[11px] text-slate-500">
        <span>
          {method === 'suc'
            ? 'The system-upgrade-controller Plans Kubetide applies — server plan first, agent plan after every control-plane node is verified.'
            : 'The privileged pod Kubetide runs on each node, one at a time for the control plane.'}
        </span>
        <button type="button" onClick={() => q.refetch()} className="inline-flex items-center gap-1 hover:text-slate-200">
          <RefreshCw size={11} className={q.isFetching ? 'animate-spin' : ''} /> Refresh
        </button>
      </div>
      {q.isLoading ? (
        <div className="flex h-[520px] items-center justify-center rounded-xl border border-white/5 bg-[#070b12]"><Loader2 className="animate-spin text-slate-600" /></div>
      ) : q.error ? (
        <p className="rounded-lg border border-red-500/20 bg-red-500/5 p-3 text-xs text-red-300">{(q.error as any)?.response?.data?.error ?? String(q.error)}</p>
      ) : (
        <>
          <CodeArea value={q.data ?? ''} height={560} />
          <div className="mt-2 flex justify-end"><CopyBtn text={q.data ?? ''} /></div>
        </>
      )}
    </div>
  )
}

// ── Code area with lightweight YAML highlighting ─────────────────────────────

function highlight(line: string) {
  const out: JSX.Element[] = []
  const c = line.match(/^(\s*)(#.*)$/)
  if (c) return [<span key="i">{c[1]}</span>, <span key="c" className="text-slate-500">{c[2]}</span>]
  const m = line.match(/^(\s*)(- )?([^:#]+?)(:)(\s+|$)(.*)$/)
  if (!m) {
    const d = line.match(/^(\s*)(- )(.*)$/)
    if (d) return [<span key="i">{d[1]}</span>, <span key="d" className="text-slate-500">{d[2]}</span>, value(d[3], 'v')]
    return [<span key="r">{line}</span>]
  }
  const [, ind, dash, key, colon, sp, rest] = m
  out.push(<span key="i">{ind}</span>)
  if (dash) out.push(<span key="d" className="text-slate-500">{dash}</span>)
  out.push(<span key="k" className="text-sky-300">{key}</span>, <span key="c" className="text-slate-500">{colon}</span>, <span key="s">{sp}</span>)
  if (rest) out.push(value(rest, 'v'))
  return out
}

function value(v: string, key: string) {
  let cls = 'text-emerald-300'
  if (/^(true|false|null)$/.test(v.trim())) cls = 'text-violet-300'
  else if (/^-?\d+(\.\d+)?$/.test(v.trim())) cls = 'text-amber-300'
  else if (/^[|>]-?$/.test(v.trim())) cls = 'text-slate-500'
  return <span key={key} className={cls}>{v}</span>
}

function CodeArea({ value, onChange, height }: { value: string; onChange?: (v: string) => void; height: number }) {
  const taRef = useRef<HTMLTextAreaElement>(null)
  const preRef = useRef<HTMLPreElement>(null)
  const gutterRef = useRef<HTMLDivElement>(null)
  const lines = value.split('\n')
  const sync = () => {
    const ta = taRef.current
    if (!ta) return
    if (preRef.current) { preRef.current.scrollTop = ta.scrollTop; preRef.current.scrollLeft = ta.scrollLeft }
    if (gutterRef.current) gutterRef.current.scrollTop = ta.scrollTop
  }
  useLayoutEffect(sync)
  const shared = 'm-0 whitespace-pre p-3 font-mono text-[12px] leading-[1.6] [tab-size:2]'
  return (
    <div className="flex overflow-hidden rounded-xl border border-white/5 bg-[#070b12]" style={{ height }}>
      <div ref={gutterRef} className="select-none overflow-hidden border-r border-white/5 py-3 pl-3 pr-2 text-right font-mono text-[12px] leading-[1.6] text-slate-700">
        {lines.map((_, i) => <div key={i}>{i + 1}</div>)}
      </div>
      <div className="relative min-w-0 flex-1">
        <pre ref={preRef} aria-hidden className={`${shared} absolute inset-0 overflow-hidden text-slate-300`}>
          {lines.map((l, i) => <div key={i}>{highlight(l)}{l === '' ? ' ' : null}</div>)}
        </pre>
        <textarea ref={taRef} value={value} readOnly={!onChange} spellCheck={false} onScroll={sync}
          onChange={e => onChange?.(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Tab' && onChange) {
              e.preventDefault()
              const t = e.currentTarget, s = t.selectionStart
              onChange(value.slice(0, s) + '  ' + value.slice(t.selectionEnd))
              requestAnimationFrame(() => { t.selectionStart = t.selectionEnd = s + 2 })
            }
          }}
          className={`${shared} absolute inset-0 h-full w-full resize-none overflow-auto bg-transparent text-transparent caret-sky-300 outline-none selection:bg-sky-500/30`} />
      </div>
    </div>
  )
}

function CopyBtn({ text }: { text: string }) {
  const [done, setDone] = useState(false)
  return (
    <button type="button" onClick={() => { navigator.clipboard?.writeText(text); setDone(true); setTimeout(() => setDone(false), 1200) }}
      className="inline-flex items-center gap-1 text-[11px] text-slate-500 hover:text-slate-200">
      {done ? <Check size={11} className="text-emerald-400" /> : <Copy size={11} />} {done ? 'Copied' : 'Copy'}
    </button>
  )
}
