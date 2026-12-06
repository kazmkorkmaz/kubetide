import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Check, Copy, Loader2, PlugZap, CheckCircle2 } from 'lucide-react'
import { getCluster } from '../api/client'
import type { AgentSetup } from '../api/types'

/** Shows the agent manifest once and waits until the agent connects. */
export function AgentSetupPanel({ setup, onDone }: { setup: AgentSetup; onDone?: () => void }) {
  const [copied, setCopied] = useState(false)
  const { data: cluster } = useQuery({
    queryKey: ['cluster', setup.cluster.id, 'agent-wait'],
    queryFn: () => getCluster(setup.cluster.id),
    refetchInterval: q => (q.state.data?.agent ? false : 3000),
  })
  const connected = !!cluster?.agent

  const copy = async () => {
    await navigator.clipboard.writeText(setup.manifest)
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  return (
    <div className="space-y-4">
      <div className="flex items-start gap-3 rounded-xl border border-amber-700/30 bg-amber-900/10 p-3 text-xs text-amber-200/90">
        <PlugZap size={16} className="mt-0.5 flex-shrink-0 text-amber-400" />
        <div className="space-y-1">
          <p>Apply this manifest in <b>{setup.cluster.name}</b>. The agent connects out to <code className="text-amber-100">{setup.server_url}</code> — no inbound access to the cluster is needed.</p>
          <p className="text-amber-200/70">The manifest contains the agent's token and is shown only now. If you lose it, generate a new one from the cluster page (the old token stops working).</p>
        </div>
      </div>

      <div className="relative">
        <pre className="max-h-72 overflow-auto rounded-xl border border-[#1f2937] bg-[#0b1018] p-4 font-mono text-[11px] leading-relaxed text-slate-300">{setup.manifest}</pre>
        <button onClick={copy} className="btn-secondary btn-sm absolute right-3 top-3 gap-1.5">
          {copied ? <Check size={12} /> : <Copy size={12} />} {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
      <p className="font-mono text-[11px] text-slate-500">kubectl apply -f kubetide-agent.yaml &nbsp;·&nbsp; or paste: kubectl apply -f - &lt;&lt;'EOF' … EOF</p>

      <div className={`flex items-center gap-2 rounded-xl border px-3 py-2.5 text-sm ${connected ? 'border-emerald-700/40 bg-emerald-900/10 text-emerald-300' : 'border-[#1f2937] text-slate-400'}`}>
        {connected
          ? <><CheckCircle2 size={15} /> Agent connected{cluster?.agent?.agent_version ? ` (${cluster.agent.agent_version})` : ''} from {cluster?.agent?.remote_addr}</>
          : <><Loader2 size={15} className="animate-spin" /> Waiting for the agent to connect…</>}
        {onDone && <button onClick={onDone} className="btn-secondary btn-sm ml-auto">{connected ? 'Done' : 'Close'}</button>}
      </div>
    </div>
  )
}
