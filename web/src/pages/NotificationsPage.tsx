import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { deleteChannel, getChannels, getNotificationEvents, saveChannel, testChannel } from '../api/client'
import type { ChannelType, NotificationChannel, Severity } from '../api/types'
import { Layout } from '../components/Layout'
import { relativeTime } from '../components/viz'
import { Field } from './SettingsPage'
import { AlertCircle, Bell, CheckCircle2, Loader2, Pencil, Plus, Send, Trash2, X } from 'lucide-react'

const TYPES: Record<ChannelType, { label: string; hint: string }> = {
  slack: { label: 'Slack', hint: 'Incoming webhook' },
  teams: { label: 'Microsoft Teams', hint: 'Workflows (Power Automate) webhook' },
  email: { label: 'Email', hint: 'SMTP' },
  webhook: { label: 'Webhook', hint: 'JSON POST, HMAC signed' },
}

const blank = (): Partial<NotificationChannel> => ({
  name: '', type: 'slack', config: {}, events: [], min_severity: 'warning', enabled: true,
})

export function NotificationsPage() {
  const qc = useQueryClient()
  const { data: channels = [], isLoading } = useQuery({ queryKey: ['channels'], queryFn: getChannels, refetchInterval: 15_000 })
  const { data: events = [] } = useQuery({ queryKey: ['notify-events'], queryFn: getNotificationEvents })
  const [edit, setEdit] = useState<Partial<NotificationChannel> | null>(null)
  const [result, setResult] = useState<Record<string, { ok: boolean; text: string }>>({})

  const del = useMutation({ mutationFn: deleteChannel, onSuccess: () => qc.invalidateQueries({ queryKey: ['channels'] }) })
  const test = useMutation({
    mutationFn: testChannel,
    onSuccess: (r, id) => { setResult(x => ({ ...x, [id]: { ok: true, text: r.message } })); qc.invalidateQueries({ queryKey: ['channels'] }) },
    onError: (e: any, id) => { setResult(x => ({ ...x, [id]: { ok: false, text: e.response?.data?.error ?? 'failed' } })); qc.invalidateQueries({ queryKey: ['channels'] }) },
  })

  return (
    <Layout>
      <div className="mx-auto max-w-[1200px] space-y-6 p-8">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-white"><Bell size={22} className="text-cyan-400" /> Notifications</h1>
            <p className="mt-1 text-sm text-slate-500">Tell people when upgrades wait for approval, fail, or when a cluster goes down</p>
          </div>
          <button onClick={() => setEdit(blank())} className="btn-primary btn-sm"><Plus size={13} /> Add channel</button>
        </div>

        {edit && <ChannelForm initial={edit} events={events} onClose={() => setEdit(null)} />}

        <div className="overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723]">
          {isLoading ? <div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
            : channels.length === 0 ? <p className="py-16 text-center text-sm text-slate-500">No channels yet</p>
            : channels.map(c => (
              <div key={c.id} className="flex flex-wrap items-center gap-4 border-b border-white/[0.04] px-5 py-3.5 last:border-0">
                <div className="min-w-[220px] flex-1">
                  <p className="font-medium text-white">{c.name} {!c.enabled && <span className="ml-1 text-[11px] text-slate-500">(disabled)</span>}</p>
                  <p className="text-[11px] text-slate-500">
                    {TYPES[c.type]?.label} · {c.events.length ? `${c.events.length} event type${c.events.length > 1 ? 's' : ''}` : 'all events'} · {c.min_severity} and above
                  </p>
                </div>
                <div className="w-64 text-xs">
                  {result[c.id] ? (
                    <p className={result[c.id].ok ? 'text-emerald-400' : 'text-red-400'}>{result[c.id].text}</p>
                  ) : c.last_error ? (
                    <p className="truncate text-red-400" title={c.last_error}><AlertCircle size={11} className="mr-1 inline" />{c.last_error}</p>
                  ) : c.last_sent ? (
                    <p className="text-slate-500"><CheckCircle2 size={11} className="mr-1 inline text-emerald-500" />last sent {relativeTime(c.last_sent)}</p>
                  ) : <p className="text-slate-600">nothing sent yet</p>}
                </div>
                <div className="flex gap-1">
                  <button onClick={() => test.mutate(c.id)} disabled={test.isPending && test.variables === c.id} className="btn-ghost btn-xs" title="Send a test">
                    {test.isPending && test.variables === c.id ? <Loader2 size={13} className="animate-spin" /> : <Send size={13} />}
                  </button>
                  <button onClick={() => setEdit(c)} className="btn-ghost btn-xs" title="Edit"><Pencil size={13} /></button>
                  <button onClick={() => confirm(`Delete channel “${c.name}”?`) && del.mutate(c.id)} className="btn-ghost btn-xs hover:text-red-400" title="Delete"><Trash2 size={13} /></button>
                </div>
              </div>
            ))}
        </div>
      </div>
    </Layout>
  )
}

function ChannelForm({ initial, events, onClose }: { initial: Partial<NotificationChannel>; events: { type: string; description: string }[]; onClose: () => void }) {
  const qc = useQueryClient()
  const [c, setC] = useState<Partial<NotificationChannel>>({ ...initial, config: { ...(initial.config ?? {}) }, events: [...(initial.events ?? [])] })
  const [error, setError] = useState('')
  const cfg = c.config ?? {}
  const setCfg = (k: string, v: unknown) => setC({ ...c, config: { ...cfg, [k]: v } })
  const save = useMutation({
    mutationFn: () => saveChannel(c),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['channels'] }); onClose() },
    onError: (e: any) => setError(e.response?.data?.error ?? 'Save failed'),
  })
  const toggleEvent = (t: string) => setC({ ...c, events: c.events!.includes(t) ? c.events!.filter(x => x !== t) : [...c.events!, t] })
  const str = (k: string) => (cfg[k] ?? '') as string

  return (
    <div className="card space-y-4 border-cyan-700/30">
      <div className="flex items-center justify-between">
        <h2 className="text-sm font-semibold text-white">{c.id ? 'Edit channel' : 'New channel'}</h2>
        <button onClick={onClose} className="btn-ghost btn-xs"><X size={14} /></button>
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        <Field label="Name"><input className="input" value={c.name} onChange={e => setC({ ...c, name: e.target.value })} placeholder="#platform-alerts" /></Field>
        <Field label="Type">
          <select className="input" value={c.type} disabled={!!c.id} onChange={e => setC({ ...c, type: e.target.value as ChannelType, config: {} })}>
            {Object.entries(TYPES).map(([k, v]) => <option key={k} value={k}>{v.label} — {v.hint}</option>)}
          </select>
        </Field>

        {(c.type === 'slack' || c.type === 'teams') && (
          <Field label="Webhook URL" className="md:col-span-2" hint={c.id ? 'Leave as is to keep the stored URL' : undefined}>
            <input className="input font-mono text-xs" value={str('webhook_url')} onChange={e => setCfg('webhook_url', e.target.value)} placeholder="https://…" />
          </Field>
        )}
        {c.type === 'webhook' && (
          <>
            <Field label="URL" className="md:col-span-2"><input className="input font-mono text-xs" value={str('url')} onChange={e => setCfg('url', e.target.value)} placeholder="https://hooks.example.com/kubetide" /></Field>
            <Field label="Signing secret (optional)" hint="Body HMAC-SHA256 in the X-Kubetide-Signature header">
              <input className="input" type="password" autoComplete="new-password" value={str('secret')} onChange={e => setCfg('secret', e.target.value)} />
            </Field>
          </>
        )}
        {c.type === 'email' && (
          <>
            <Field label="SMTP host"><input className="input" value={str('host')} onChange={e => setCfg('host', e.target.value)} placeholder="smtp.corp.local" /></Field>
            <Field label="Port"><input className="input" type="number" value={cfg.port ?? 587} onChange={e => setCfg('port', Number(e.target.value))} /></Field>
            <Field label="Security">
              <select className="input" value={str('tls') || 'starttls'} onChange={e => setCfg('tls', e.target.value)}>
                <option value="starttls">STARTTLS</option><option value="tls">TLS (implicit, 465)</option><option value="none">None</option>
              </select>
            </Field>
            <Field label="From"><input className="input" value={str('from')} onChange={e => setCfg('from', e.target.value)} placeholder="kubetide@corp.local" /></Field>
            <Field label="Username (optional)"><input className="input" autoComplete="off" value={str('username')} onChange={e => setCfg('username', e.target.value)} /></Field>
            <Field label="Password (optional)"><input className="input" type="password" autoComplete="new-password" value={str('password')} onChange={e => setCfg('password', e.target.value)} /></Field>
            <Field label="Recipients" className="md:col-span-2" hint="Comma separated">
              <input className="input" value={((cfg.to ?? []) as string[]).join(', ')}
                onChange={e => setCfg('to', e.target.value.split(',').map(s => s.trim()).filter(Boolean))} placeholder="platform@corp.local, oncall@corp.local" />
            </Field>
            <label className="flex items-center gap-2 text-xs text-slate-400 md:col-span-2">
              <input type="checkbox" checked={!!cfg.insecure_skip_verify} onChange={e => setCfg('insecure_skip_verify', e.target.checked)} />
              Accept a self-signed certificate on the relay
            </label>
          </>
        )}

        <Field label="Minimum severity">
          <select className="input" value={c.min_severity} onChange={e => setC({ ...c, min_severity: e.target.value as Severity })}>
            <option value="info">Info — everything</option><option value="warning">Warning and critical</option><option value="critical">Critical only</option>
          </select>
        </Field>
        <label className="flex items-center gap-2 self-end pb-2 text-sm text-slate-300">
          <input type="checkbox" checked={!!c.enabled} onChange={e => setC({ ...c, enabled: e.target.checked })} /> Enabled
        </label>
      </div>

      <div>
        <p className="label">Events <span className="normal-case text-slate-500">— none selected = all</span></p>
        <div className="grid gap-1.5 md:grid-cols-2">
          {events.filter(e => e.type !== 'test').map(e => (
            <label key={e.type} className="flex items-start gap-2 text-xs">
              <input type="checkbox" className="mt-0.5" checked={c.events!.includes(e.type)} onChange={() => toggleEvent(e.type)} />
              <span><span className="font-mono text-slate-300">{e.type}</span><span className="block text-slate-500">{e.description}</span></span>
            </label>
          ))}
        </div>
      </div>

      {error && <p className="flex items-center gap-2 text-sm text-red-400"><AlertCircle size={14} /> {error}</p>}
      <div className="flex justify-end gap-2">
        <button onClick={onClose} className="btn-secondary btn-sm">Cancel</button>
        <button onClick={() => { setError(''); save.mutate() }} disabled={save.isPending} className="btn-primary btn-sm">
          {save.isPending && <Loader2 size={13} className="animate-spin" />} Save
        </button>
      </div>
    </div>
  )
}
