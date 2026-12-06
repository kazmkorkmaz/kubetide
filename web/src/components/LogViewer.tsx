import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ArrowDown, Download, Search, Pause, Play, WrapText } from 'lucide-react'
import { getUpgradeLogs } from '../api/client'
import type { LogEntry } from '../api/types'

interface Props {
  jobId: string
  isActive: boolean
  height?: number
}

type Line = { key: string; level: string; source: string; message: string; timestamp: string }

const LEVEL_TEXT: Record<string, string> = {
  info: 'text-slate-300',
  warn: 'text-amber-300',
  error: 'text-red-400',
}

// Fixed source → color; node sources share one hue and are told apart by name.
function sourceColor(src: string) {
  if (src === 'engine') return 'text-sky-400'
  if (src === 'suc' || src === 'suc-install') return 'text-violet-300'
  if (src.startsWith('node/')) return 'text-teal-300'
  return 'text-slate-500'
}

/**
 * Terminal-style log viewer. Scrolling is confined to its own box (never scrollIntoView,
 * which drags the whole page), and follow mode pauses as soon as the user scrolls up.
 */
export function LogViewer({ jobId, isActive, height = 520 }: Props) {
  const [lines, setLines] = useState<Line[]>([])
  const seen = useRef(new Set<string>())
  const [follow, setFollow] = useState(true)
  const [paused, setPaused] = useState(false)
  const [wrap, setWrap] = useState(true)
  const [query, setQuery] = useState('')
  const [level, setLevel] = useState<'all' | 'warn' | 'error'>('all')
  const [source, setSource] = useState('all')
  const [connected, setConnected] = useState(false)
  const boxRef = useRef<HTMLDivElement>(null)
  const pending = useRef<Line[]>([])

  // History (DB) and the socket stamp the same line a few ms apart, so dedupe on
  // source+message within a ±1s window.
  const keysFor = (l: Line) => {
    const t = Math.floor(new Date(l.timestamp).getTime() / 1000)
    return [t - 1, t, t + 1].map(s => `${s}|${l.source}|${l.message}`)
  }
  const add = (incoming: Line[]) => {
    const fresh = incoming.filter(l => !keysFor(l).some(k => seen.current.has(k)))
    if (!fresh.length) return
    fresh.forEach(l => seen.current.add(keysFor(l)[1]))
    setLines(prev => [...prev, ...fresh].sort((a, b) => a.timestamp.localeCompare(b.timestamp)))
  }

  // Full history (also re-read when the job stops, to pick up anything the socket missed).
  useEffect(() => {
    let cancelled = false
    getUpgradeLogs(jobId).then(logs => {
      if (cancelled) return
      add(logs.map(l => ({
        key: `${l.created_at.slice(0, 19)}|${l.source}|${l.message}`,
        level: l.level, source: l.source, message: l.message, timestamp: l.created_at,
      })))
    }).catch(() => {})
    return () => { cancelled = true }
  }, [jobId, isActive])

  // Live stream.
  useEffect(() => {
    if (!isActive) return
    const token = localStorage.getItem('token')
    const protocol = window.location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${protocol}://${window.location.host}/ws/upgrades/${jobId}/logs?token=${token}`)
    ws.onopen = () => setConnected(true)
    ws.onclose = () => setConnected(false)
    ws.onmessage = (e) => {
      try {
        const entry: LogEntry = JSON.parse(e.data)
        const line = {
          key: `${entry.timestamp.slice(0, 19)}|${entry.source}|${entry.message}`,
          level: entry.level, source: entry.source, message: entry.message, timestamp: entry.timestamp,
        }
        if (pausedRef.current) pending.current.push(line)
        else add([line])
      } catch { /* ignore malformed frames */ }
    }
    return () => ws.close()
  }, [jobId, isActive])

  const pausedRef = useRef(paused)
  useEffect(() => {
    pausedRef.current = paused
    if (!paused && pending.current.length) {
      add(pending.current)
      pending.current = []
    }
  }, [paused])

  const sources = useMemo(() => [...new Set(lines.map(l => l.source))].sort(), [lines])
  const q = query.trim().toLowerCase()
  const visible = lines.filter(l =>
    (level === 'all' || (level === 'warn' ? l.level !== 'info' : l.level === 'error')) &&
    (source === 'all' || l.source === source) &&
    (!q || l.message.toLowerCase().includes(q) || l.source.toLowerCase().includes(q)))

  // Keep the box pinned to the bottom while following — scroll the box, not the page.
  useLayoutEffect(() => {
    const el = boxRef.current
    if (el && follow) el.scrollTop = el.scrollHeight
  }, [visible.length, follow, wrap])

  const onScroll = () => {
    const el = boxRef.current
    if (!el) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24
    if (atBottom !== follow) setFollow(atBottom)
  }

  const download = () => {
    const text = lines.map(l => `${l.timestamp}\t${l.level.toUpperCase()}\t[${l.source}]\t${l.message}`).join('\n')
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
    a.download = `upgrade-${jobId.slice(0, 8)}.log`
    a.click()
    URL.revokeObjectURL(a.href)
  }

  const counts = {
    warn: lines.filter(l => l.level === 'warn').length,
    error: lines.filter(l => l.level === 'error').length,
  }

  return (
    <div className="overflow-hidden rounded-xl border border-[#1e2a3d] bg-[#05090f]">
      {/* toolbar */}
      <div className="flex flex-wrap items-center gap-2 border-b border-[#1e2a3d] bg-[#0a111c] px-3 py-2">
        <div className="relative">
          <Search size={12} className="pointer-events-none absolute left-2 top-1/2 -translate-y-1/2 text-slate-500" />
          <input value={query} onChange={e => setQuery(e.target.value)} placeholder="Filter…"
            className="h-7 w-44 rounded-md border border-white/10 bg-black/30 pl-7 pr-2 text-xs text-slate-200 placeholder-slate-600 focus:border-sky-500/50 focus:outline-none" />
        </div>
        <div className="flex h-7 overflow-hidden rounded-md border border-white/10 text-[11px]">
          {(['all', 'warn', 'error'] as const).map(l => (
            <button key={l} onClick={() => setLevel(l)}
              className={`px-2.5 ${level === l ? 'bg-white/10 text-white' : 'text-slate-400 hover:text-slate-200'}`}>
              {l === 'all' ? 'All' : l === 'warn' ? `Warn+ ${counts.warn + counts.error || ''}` : `Errors ${counts.error || ''}`}
            </button>
          ))}
        </div>
        {sources.length > 1 && (
          <select value={source} onChange={e => setSource(e.target.value)}
            className="h-7 rounded-md border border-white/10 bg-black/30 px-2 text-[11px] text-slate-300 focus:outline-none">
            <option value="all">All sources</option>
            {sources.map(s => <option key={s} value={s}>{s}</option>)}
          </select>
        )}
        <div className="ml-auto flex items-center gap-1">
          {isActive && (
            <span className={`mr-2 inline-flex items-center gap-1.5 text-[11px] ${connected ? 'text-emerald-400' : 'text-slate-500'}`}>
              <span className={`h-1.5 w-1.5 rounded-full ${connected ? 'animate-pulse bg-emerald-400' : 'bg-slate-500'}`} />
              {connected ? 'live' : 'connecting'}
            </span>
          )}
          {isActive && (
            <IconBtn title={paused ? 'Resume stream' : 'Pause stream'} onClick={() => setPaused(p => !p)} active={paused}>
              {paused ? <Play size={13} /> : <Pause size={13} />}
            </IconBtn>
          )}
          <IconBtn title="Wrap lines" onClick={() => setWrap(w => !w)} active={wrap}><WrapText size={13} /></IconBtn>
          <IconBtn title="Download log" onClick={download}><Download size={13} /></IconBtn>
        </div>
      </div>

      {/* lines */}
      <div className="relative">
        <div ref={boxRef} onScroll={onScroll} className="overflow-auto overscroll-contain py-2 font-mono text-[12px] leading-[1.65]"
          style={{ height }}>
          {visible.length === 0 && (
            <p className="px-4 text-slate-600">{lines.length ? 'No lines match the filter' : isActive ? 'Waiting for logs…' : 'No logs recorded'}</p>
          )}
          {visible.map((l, i) => (
            <div key={l.key + i} className={`flex gap-3 px-4 hover:bg-white/[0.03] ${l.level === 'error' ? 'bg-red-500/[0.06]' : ''}`}>
              <span className="w-[68px] flex-shrink-0 select-none text-slate-600 tabular-nums">
                {new Date(l.timestamp).toLocaleTimeString([], { hour12: false })}
              </span>
              <span className={`w-[132px] flex-shrink-0 truncate ${sourceColor(l.source)}`} title={l.source}>{l.source}</span>
              <span className={`min-w-0 flex-1 ${wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre'} ${LEVEL_TEXT[l.level] ?? 'text-slate-300'}`}>
                {l.level !== 'info' && <span className="mr-1.5 font-semibold uppercase">{l.level}</span>}
                {highlight(l.message, q)}
              </span>
            </div>
          ))}
        </div>

        {!follow && (
          <button
            onClick={() => { setFollow(true); const el = boxRef.current; if (el) el.scrollTop = el.scrollHeight }}
            className="absolute bottom-3 right-4 inline-flex items-center gap-1.5 rounded-full border border-sky-500/40 bg-[#0b1626] px-3 py-1.5 text-xs text-sky-300 shadow-lg shadow-black/50 hover:bg-[#0f1f35]"
          >
            <ArrowDown size={12} /> Jump to latest
          </button>
        )}
      </div>

      <div className="flex items-center justify-between border-t border-[#1e2a3d] bg-[#0a111c] px-3 py-1.5 text-[11px] text-slate-500">
        <span className="tabular-nums">{visible.length === lines.length ? `${lines.length} lines` : `${visible.length} / ${lines.length} lines`}</span>
        <span>{paused ? `paused · ${pending.current.length} buffered` : follow ? 'following' : 'scrolled up — follow paused'}</span>
      </div>
    </div>
  )
}

function IconBtn({ children, onClick, title, active }: { children: React.ReactNode; onClick: () => void; title: string; active?: boolean }) {
  return (
    <button title={title} onClick={onClick}
      className={`flex h-7 w-7 items-center justify-center rounded-md border ${active ? 'border-sky-500/40 bg-sky-500/10 text-sky-300' : 'border-transparent text-slate-400 hover:bg-white/5 hover:text-slate-200'}`}>
      {children}
    </button>
  )
}

function highlight(text: string, q: string) {
  if (!q) return text
  const i = text.toLowerCase().indexOf(q)
  if (i < 0) return text
  return <>{text.slice(0, i)}<mark className="rounded bg-amber-400/30 px-0.5 text-amber-100">{text.slice(i, i + q.length)}</mark>{text.slice(i + q.length)}</>
}
