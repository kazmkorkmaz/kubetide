import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { checkReleases, getReleaseStatus, getSettings, putSettings } from '../api/client'
import type { AppSettings } from '../api/types'
import { Layout } from '../components/Layout'
import { relativeTime } from '../components/viz'
import { AlertCircle, CheckCircle2, Globe, Loader2, RefreshCw, Save, ScrollText, Settings, Tag } from 'lucide-react'

const INTERVALS = [
  { v: '1h', l: 'Every hour' }, { v: '6h', l: 'Every 6 hours' }, { v: '12h', l: 'Every 12 hours' },
  { v: '24h', l: 'Daily' }, { v: '168h', l: 'Weekly' },
]
const DISTROS = ['k3s', 'rke2']

export function SettingsPage() {
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['settings'], queryFn: getSettings })
  const { data: rel } = useQuery({ queryKey: ['releases'], queryFn: getReleaseStatus, refetchInterval: 30_000 })
  const [s, setS] = useState<AppSettings | null>(null)
  const [manual, setManual] = useState<Record<string, string>>({})
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  useEffect(() => {
    if (!data) return
    setS(data)
    setManual(Object.fromEntries(DISTROS.map(d => [d, (data.releases.manual_versions?.[d] ?? []).join('\n')])))
  }, [data])

  const save = useMutation({
    mutationFn: () => {
      const mv = Object.fromEntries(DISTROS.map(d => [d, manual[d].split(/[\s,]+/).filter(Boolean)]))
      return putSettings({ ...s!, releases: { ...s!.releases, manual_versions: mv } })
    },
    onSuccess: d => {
      qc.setQueryData(['settings'], d)
      qc.invalidateQueries({ queryKey: ['releases'] })
      setMsg({ ok: true, text: 'Saved — every replica applies it within seconds.' })
    },
    onError: (e: any) => setMsg({ ok: false, text: e.response?.data?.error ?? 'Save failed' }),
  })
  const check = useMutation({
    mutationFn: checkReleases,
    onSuccess: d => qc.setQueryData(['releases'], d),
    onError: (e: any) => setMsg({ ok: false, text: e.response?.data?.error ?? 'Check failed' }),
  })

  if (!s) return <Layout><div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div></Layout>
  const p = s.proxy, r = s.releases
  const setP = (v: Partial<AppSettings['proxy']>) => setS({ ...s, proxy: { ...p, ...v } })
  const setR = (v: Partial<AppSettings['releases']>) => setS({ ...s, releases: { ...r, ...v } })

  return (
    <Layout>
      <div className="mx-auto max-w-[960px] space-y-6 p-8">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-white"><Settings size={22} className="text-cyan-400" /> Settings</h1>
            <p className="mt-1 text-sm text-slate-500">Outbound proxy, release checks and audit retention — stored in the database, shared by all replicas</p>
          </div>
          <button onClick={() => { setMsg(null); save.mutate() }} disabled={save.isPending} className="btn-primary btn-sm">
            {save.isPending ? <Loader2 size={13} className="animate-spin" /> : <Save size={13} />} Save
          </button>
        </div>
        {msg && (
          <div className={`flex items-center gap-2 rounded-lg border p-3 text-sm ${msg.ok ? 'border-emerald-800/40 bg-emerald-900/20 text-emerald-300' : 'border-red-800/40 bg-red-900/20 text-red-400'}`}>
            {msg.ok ? <CheckCircle2 size={14} /> : <AlertCircle size={14} />} {msg.text}
          </div>
        )}

        {/* proxy */}
        <section className="card space-y-4">
          <Head icon={Globe} title="Outbound proxy"
            text="Used for release checks, notifications and every cluster whose proxy setting is “global”. Clusters can override it (custom proxy or direct) in their settings." />
          <label className="flex items-center gap-2 text-sm text-slate-300">
            <input type="checkbox" checked={p.enabled} onChange={e => setP({ enabled: e.target.checked })} />
            Use a proxy <span className="text-xs text-slate-500">(off: the HTTPS_PROXY / NO_PROXY environment of the server applies)</span>
          </label>
          {p.enabled && (
            <div className="grid gap-4 md:grid-cols-2">
              <Field label="Proxy URL" className="md:col-span-2">
                <input className="input" placeholder="http://proxy.corp.local:3128" value={p.url} onChange={e => setP({ url: e.target.value })} />
              </Field>
              <Field label="Username"><input className="input" autoComplete="off" value={p.username} onChange={e => setP({ username: e.target.value })} /></Field>
              <Field label="Password"><input className="input" type="password" autoComplete="new-password" value={p.password} onChange={e => setP({ password: e.target.value })} /></Field>
              <Field label="No proxy" className="md:col-span-2" hint="Comma separated: hosts, .domains, IPs and CIDRs reached directly — e.g. internal API servers">
                <input className="input font-mono text-xs" placeholder="localhost,127.0.0.1,10.0.0.0/8,.corp.local,.svc" value={p.no_proxy} onChange={e => setP({ no_proxy: e.target.value })} />
              </Field>
            </div>
          )}
        </section>

        {/* releases */}
        <section className="card space-y-4">
          <Head icon={Tag} title="Release checks"
            text="Kubetide learns available k3s / RKE2 versions in the background — never while you work. In air-gapped installs, turn checks off and list the versions your mirror offers." />
          <div className="grid gap-2 md:grid-cols-3">
            {([
              ['scheduled', 'Scheduled', 'check GitHub (or a mirror) on a schedule'],
              ['manual', 'Manual', 'only when you press “Check now”'],
              ['offline', 'Offline / air-gapped', 'never go online; use the list below'],
            ] as const).map(([v, l, d]) => (
              <button key={v} onClick={() => setR({ mode: v })}
                className={`rounded-xl border p-3 text-left ${r.mode === v ? 'border-cyan-600/50 bg-cyan-600/10' : 'border-[#1f2937] hover:border-slate-600'}`}>
                <p className="text-sm font-medium text-white">{l}</p>
                <p className="text-[11px] text-slate-500">{d}</p>
              </button>
            ))}
          </div>
          {r.mode !== 'offline' && (
            <div className="grid gap-4 md:grid-cols-2">
              {r.mode === 'scheduled' && (
                <Field label="Interval">
                  <select className="input" value={r.interval} onChange={e => setR({ interval: e.target.value })}>
                    {!INTERVALS.some(i => i.v === r.interval) && <option value={r.interval}>{r.interval}</option>}
                    {INTERVALS.map(i => <option key={i.v} value={i.v}>{i.l}</option>)}
                  </select>
                </Field>
              )}
              <Field label="GitHub API" hint="A GitHub Enterprise or mirror API also works">
                <input className="input" value={r.api_base} onChange={e => setR({ api_base: e.target.value })} />
              </Field>
              <Field label="Token (optional)" hint="Raises GitHub's rate limit">
                <input className="input" type="password" autoComplete="new-password" value={r.token ?? ''} onChange={e => setR({ token: e.target.value })} />
              </Field>
            </div>
          )}
          <div>
            <p className="label">{r.mode === 'offline' ? 'Available versions' : 'Extra versions (optional)'}</p>
            <p className="mb-2 text-[11px] text-slate-500">
              {r.mode === 'offline' ? 'One per line — the versions mirrored in your registry, e.g. v1.31.4+k3s1.' : 'Used only while no release list was fetched yet.'}
            </p>
            <div className="grid gap-4 md:grid-cols-2">
              {DISTROS.map(d => (
                <div key={d}>
                  <p className="mb-1 text-xs text-slate-400">{d}</p>
                  <textarea className="input h-28 font-mono text-xs" placeholder={d === 'k3s' ? 'v1.31.4+k3s1' : 'v1.31.4+rke2r1'}
                    value={manual[d] ?? ''} onChange={e => setManual({ ...manual, [d]: e.target.value })} />
                </div>
              ))}
            </div>
          </div>

          <div className="rounded-xl border border-white/5 bg-black/20 p-4">
            <div className="mb-3 flex items-center justify-between">
              <p className="text-xs text-slate-400">
                {rel?.last_check && !rel.last_check.startsWith('0001') ? <>Last check {relativeTime(rel.last_check)}{rel.checked_by && ` by ${rel.checked_by}`}</> : 'Never checked'}
                {rel?.next_check && <> · next {relativeTime(rel.next_check)}</>}
              </p>
              {r.mode !== 'offline' && (
                <button onClick={() => { setMsg(null); check.mutate() }} disabled={check.isPending} className="btn-secondary btn-xs">
                  {check.isPending ? <Loader2 size={12} className="animate-spin" /> : <RefreshCw size={12} />} Check now
                </button>
              )}
            </div>
            <table className="w-full text-xs">
              <thead><tr className="text-left text-[11px] uppercase tracking-wider text-slate-600"><th className="pb-1">Distro</th><th>Source</th><th>Versions</th><th>Stable</th><th>Status</th></tr></thead>
              <tbody>
                {Object.entries(rel?.distros ?? {}).map(([d, v]) => (
                  <tr key={d} className="text-slate-300">
                    <td className="py-1">{d}</td>
                    <td>{v.source}</td>
                    <td className="tabular-nums">{v.count}</td>
                    <td className="font-mono">{v.stable || '—'}</td>
                    <td>{v.error ? <span className="text-red-400" title={v.error}>error {v.error_at && relativeTime(v.error_at)}</span>
                      : v.fetched_at && !v.fetched_at.startsWith('0001') ? <span className="text-emerald-400">ok {relativeTime(v.fetched_at)}</span> : <span className="text-slate-500">—</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>

        {/* audit */}
        <section className="card space-y-4">
          <Head icon={ScrollText} title="Audit log" text="Older events are deleted automatically." />
          <Field label="Keep events for (days)" className="max-w-xs">
            <input className="input" type="number" min={1} value={s.audit.retention_days}
              onChange={e => setS({ ...s, audit: { retention_days: Number(e.target.value) } })} />
          </Field>
        </section>
      </div>
    </Layout>
  )
}

function Head({ icon: Icon, title, text }: { icon: typeof Globe; title: string; text: string }) {
  return (
    <div>
      <h2 className="flex items-center gap-2 text-sm font-semibold text-white"><Icon size={15} className="text-cyan-400" /> {title}</h2>
      <p className="mt-0.5 text-xs text-slate-500">{text}</p>
    </div>
  )
}

export function Field({ label, hint, className, children }: { label: string; hint?: string; className?: string; children: React.ReactNode }) {
  return (
    <div className={className}>
      <label className="label">{label}</label>
      {children}
      {hint && <p className="mt-1 text-[11px] text-slate-500">{hint}</p>}
    </div>
  )
}
