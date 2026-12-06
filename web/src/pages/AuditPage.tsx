import { Fragment, useState } from 'react'
import { useInfiniteQuery } from '@tanstack/react-query'
import { auditCSV, getAudit } from '../api/client'
import type { AuditEvent } from '../api/types'
import { Layout } from '../components/Layout'
import { relativeTime } from '../components/viz'
import { CheckCircle2, Download, Loader2, ScrollText, Search, XCircle } from 'lucide-react'

const PAGE = 100

export function AuditPage() {
  const [user, setUser] = useState('')
  const [action, setAction] = useState('')
  const [text, setText] = useState('')
  const [onlyFailed, setOnlyFailed] = useState(false)
  const [open, setOpen] = useState<number | null>(null)
  const q = { user: user || undefined, action: action || undefined, q: text || undefined, failed: onlyFailed || undefined }

  const { data, isLoading, fetchNextPage, hasNextPage, isFetchingNextPage } = useInfiniteQuery({
    queryKey: ['audit', q],
    queryFn: ({ pageParam }) => getAudit({ ...q, limit: PAGE, before: pageParam || undefined }),
    initialPageParam: 0,
    getNextPageParam: (last: AuditEvent[]) => (last.length === PAGE ? last[last.length - 1].id : undefined),
    refetchInterval: 15_000,
  })
  const events = data?.pages.flat() ?? []

  const download = async () => {
    const blob = await auditCSV(q)
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = `kubetide-audit-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '')}.csv`
    a.click()
    URL.revokeObjectURL(a.href)
  }

  return (
    <Layout>
      <div className="mx-auto max-w-[1400px] space-y-6 p-8">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-white"><ScrollText size={22} className="text-cyan-400" /> Audit log</h1>
            <p className="mt-1 text-sm text-slate-500">Every sign-in and every change: who, what, when, from where — and whether it was allowed</p>
          </div>
          <button onClick={download} className="btn-secondary btn-sm"><Download size={13} /> Export CSV</button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="relative">
            <Search size={13} className="absolute left-2.5 top-2.5 text-slate-500" />
            <input className="input input-sm w-64 pl-8" placeholder="Search path, target, detail…" value={text} onChange={e => setText(e.target.value)} />
          </div>
          <input className="input input-sm w-40" placeholder="User" value={user} onChange={e => setUser(e.target.value)} />
          <input className="input input-sm w-48" placeholder="Action (e.g. upgrades.)" value={action} onChange={e => setAction(e.target.value)} />
          <label className="flex items-center gap-2 text-xs text-slate-400">
            <input type="checkbox" checked={onlyFailed} onChange={e => setOnlyFailed(e.target.checked)} /> Failed / denied only
          </label>
        </div>

        <div className="overflow-hidden rounded-2xl border border-[#1f2937] bg-[#0f1723]">
          {isLoading ? (
            <div className="py-16 text-center text-slate-500"><Loader2 className="mx-auto animate-spin" /></div>
          ) : events.length === 0 ? (
            <p className="py-16 text-center text-sm text-slate-500">No events</p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-white/5 text-left text-[11px] uppercase tracking-wider text-slate-500">
                  <th className="px-5 py-3 font-medium">Time</th>
                  <th className="px-3 py-3 font-medium">User</th>
                  <th className="px-3 py-3 font-medium">Action</th>
                  <th className="px-3 py-3 font-medium">Target</th>
                  <th className="px-3 py-3 font-medium">Result</th>
                  <th className="px-5 py-3 font-medium">IP</th>
                </tr>
              </thead>
              <tbody>
                {events.map(e => (
                  <Fragment key={e.id}>
                    <tr onClick={() => setOpen(open === e.id ? null : e.id)} className="cursor-pointer border-b border-white/[0.04] hover:bg-white/[0.02]">
                      <td className="px-5 py-2.5 text-xs text-slate-400" title={new Date(e.time).toLocaleString()}>{relativeTime(e.time)}</td>
                      <td className="px-3 py-2.5">
                        <p className="text-slate-200">{e.user || '—'}</p>
                        <p className="text-[11px] text-slate-500">{[e.role, e.source].filter(Boolean).join(' · ')}</p>
                      </td>
                      <td className="px-3 py-2.5 font-mono text-xs text-cyan-300">{e.action}</td>
                      <td className="px-3 py-2.5 text-xs text-slate-400">{e.target_type}{e.target_id && <span className="font-mono text-slate-500"> {e.target_id.slice(0, 8)}</span>}</td>
                      <td className="px-3 py-2.5 text-xs">
                        {e.success
                          ? <span className="inline-flex items-center gap-1 text-emerald-400"><CheckCircle2 size={12} /> {e.status || 'ok'}</span>
                          : <span className="inline-flex items-center gap-1 text-red-400"><XCircle size={12} /> {e.status || 'failed'}</span>}
                      </td>
                      <td className="px-5 py-2.5 font-mono text-[11px] text-slate-500">{e.ip}</td>
                    </tr>
                    {open === e.id && (
                      <tr className="border-b border-white/[0.04] bg-black/20">
                        <td colSpan={6} className="px-5 py-3 text-xs">
                          <p className="font-mono text-slate-400">{e.method} {e.path}</p>
                          {e.detail && <pre className="mt-2 whitespace-pre-wrap break-all font-mono text-[11px] text-slate-500">{e.detail}</pre>}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                ))}
              </tbody>
            </table>
          )}
        </div>
        {hasNextPage && (
          <div className="text-center">
            <button onClick={() => fetchNextPage()} disabled={isFetchingNextPage} className="btn-secondary btn-sm">
              {isFetchingNextPage ? <Loader2 size={13} className="animate-spin" /> : 'Load older'}
            </button>
          </div>
        )}
      </div>
    </Layout>
  )
}
