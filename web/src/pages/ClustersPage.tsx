import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { getClusters, getClustersLive, createCluster, createAgentCluster, deleteCluster } from '../api/client'
import { AgentSetupPanel } from '../components/AgentSetup'
import type { AgentSetup } from '../api/types'
import { distroMeta, shortVersion } from '../api/distro'
import { DistroBadge, relativeTime } from '../components/viz'
import { Layout, PageHeader } from '../components/Layout'
import {
  Plus, Server, Cpu, HardDrive, AlertTriangle, CheckCircle2,
  XCircle, Wifi, WifiOff, Trash2, ArrowRight, RefreshCw,
} from 'lucide-react'

export function ClustersPage() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [showForm, setShowForm] = useState(false)
  const [form, setForm] = useState({ name: '', api_endpoint: '', ca_cert: '', token: '' })
  const [formError, setFormError] = useState('')
  const [mode, setMode] = useState<'direct' | 'agent'>('direct')
  const [serverURL, setServerURL] = useState('')
  const [agentSetup, setAgentSetup] = useState<AgentSetup | null>(null)

  const { data: clusters = [], isLoading } = useQuery({
    queryKey: ['clusters'],
    queryFn: getClusters,
    refetchInterval: 30_000,
  })
  // reads every cluster live instead of the background inventory
  const liveRefresh = useMutation({
    mutationFn: getClustersLive,
    onSuccess: data => qc.setQueryData(['clusters'], data),
  })
  const oldest = clusters.map(c => c.observed_at).filter(Boolean).sort()[0]

  const createMut = useMutation({
    mutationFn: createCluster,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['clusters'] })
      setShowForm(false)
      setForm({ name: '', api_endpoint: '', ca_cert: '', token: '' })
      setFormError('')
    },
    onError: (err: any) => setFormError(err.response?.data?.error ?? 'Failed to add cluster'),
  })

  const createAgentMut = useMutation({
    mutationFn: () => createAgentCluster({ name: form.name, server_url: serverURL || undefined }),
    onSuccess: setup => {
      qc.invalidateQueries({ queryKey: ['clusters'] })
      setAgentSetup(setup)
      setFormError('')
    },
    onError: (err: any) => setFormError(err.response?.data?.error ?? 'Failed to add cluster'),
  })
  const closeForm = () => {
    setShowForm(false); setFormError(''); setAgentSetup(null)
    setForm({ name: '', api_endpoint: '', ca_cert: '', token: '' })
  }

  const deleteMut = useMutation({
    mutationFn: deleteCluster,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['clusters'] }),
  })

  // Stats
  const connected = clusters.filter(c => c.status === 'connected').length
  const needsUpgrade = clusters.filter(c => c.versions_behind > 0).length

  return (
    <Layout>
      <PageHeader
        title="Clusters"
        subtitle={`${clusters.length} clusters registered${oldest ? ` · state read ${relativeTime(oldest)}, refreshed in the background` : ''}`}
        actions={
          <>
            <button onClick={() => liveRefresh.mutate()} disabled={liveRefresh.isPending} className="btn-ghost btn-sm gap-1.5" title="Read every cluster live now">
              <RefreshCw size={14} className={liveRefresh.isPending ? 'animate-spin' : ''} />
              Refresh
            </button>
            <button onClick={() => setShowForm(true)} className="admin-only btn-primary btn-sm gap-1.5">
              <Plus size={14} />
              Add Cluster
            </button>
          </>
        }
      />

      <div className="p-8 space-y-6">
        {/* Summary stats */}
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-4">
          <StatCard label="Total" value={clusters.length} icon={<Server size={18} />} />
          <StatCard label="Connected" value={connected} icon={<Wifi size={18} />} color="emerald" />
          <StatCard label="Needs Upgrade" value={needsUpgrade} icon={<AlertTriangle size={18} />} color={needsUpgrade > 0 ? 'amber' : 'emerald'} />
          <StatCard label="Distributions" value={[...new Set(clusters.map(c => distroMeta(c.distro).label))].join(' · ') || '—'} icon={<CheckCircle2 size={18} />} color="indigo" mono />
        </div>

        {/* Add cluster form */}
        {showForm && (
          <div className="card border-indigo-600/30 bg-[#0d1529]">
            <div className="flex items-center justify-between mb-5">
              <h2 className="font-semibold text-white">Add New Cluster</h2>
              <button onClick={closeForm} className="text-slate-500 hover:text-white transition-colors">
                <XCircle size={18} />
              </button>
            </div>
            {agentSetup ? <AgentSetupPanel setup={agentSetup} onDone={closeForm} /> : (
            <form
              onSubmit={(e) => { e.preventDefault(); mode === 'agent' ? createAgentMut.mutate() : createMut.mutate(form) }}
              className="grid grid-cols-1 gap-4 sm:grid-cols-2"
            >
              <div className="sm:col-span-2 grid grid-cols-2 gap-2">
                {([['direct', 'Connect directly', 'Kubetide reaches the API server with a service-account token'],
                   ['agent', 'Through an agent', 'For clusters Kubetide cannot reach (private network, NAT): an agent in the cluster connects out']] as const).map(([v, l, d]) => (
                  <button type="button" key={v} onClick={() => setMode(v)}
                    className={`rounded-lg border px-3 py-2.5 text-left ${mode === v ? 'border-sky-500/50 bg-sky-500/10' : 'border-[#253041] hover:border-slate-600'}`}>
                    <p className={`text-sm ${mode === v ? 'text-white' : 'text-slate-300'}`}>{l}</p>
                    <p className="mt-0.5 text-[11px] text-slate-500">{d}</p>
                  </button>
                ))}
              </div>
              <div>
                <label className="label">Cluster Name</label>
                <input className="input" placeholder="prod-eu-west" value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })} required />
              </div>
              {mode === 'agent' ? (
              <div>
                <label className="label">Kubetide URL as seen from the cluster (optional)</label>
                <input className="input" placeholder={window.location.origin} value={serverURL}
                  onChange={(e) => setServerURL(e.target.value)} />
                <p className="mt-1 text-[11px] text-slate-500">Defaults to PUBLIC_URL or this page's address. Local k3d clusters: http://host.k3d.internal:8080</p>
              </div>
              ) : (<>
              <div>
                <label className="label">API Endpoint</label>
                <input className="input" placeholder="https://1.2.3.4:6443" value={form.api_endpoint}
                  onChange={(e) => setForm({ ...form, api_endpoint: e.target.value })} required />
              </div>
              <div className="sm:col-span-2">
                <label className="label">Service Account Token</label>
                <textarea className="input font-mono text-xs" rows={3} placeholder="eyJhbGci..."
                  value={form.token} onChange={(e) => setForm({ ...form, token: e.target.value })} required />
              </div>
              <div className="sm:col-span-2">
                <label className="label">CA Certificate (PEM, optional — leave empty to skip TLS verify)</label>
                <textarea className="input font-mono text-xs" rows={3} placeholder="-----BEGIN CERTIFICATE-----..."
                  value={form.ca_cert} onChange={(e) => setForm({ ...form, ca_cert: e.target.value })} />
              </div>
              </>)}
              {mode === 'direct' && <div className="sm:col-span-2 p-3 rounded-xl bg-indigo-900/10 border border-indigo-800/30 text-xs text-slate-400 space-y-1">
                <p className="text-indigo-400 font-medium">Registry mirrors</p>
                <p>If this cluster has private registry mirrors, Kubetide can discover them from the cluster after connecting.</p>
                <p>To enable auto-discovery, create a ConfigMap: <code className="text-slate-300">kubectl create configmap rke2-registries (or k3s-registries) --from-file=registries.yaml -n kube-system</code></p>
                <p>Mirrors can be managed per-cluster in <span className="text-indigo-400">Cluster → Settings</span> and in the <span className="text-indigo-400">Registries</span> page.</p>
              </div>}
              {formError && (
                <div className="sm:col-span-2 flex items-center gap-2 text-red-400 text-sm">
                  <XCircle size={14} /> {formError}
                </div>
              )}
              <div className="sm:col-span-2 flex gap-3">
                <button type="submit" className="btn-primary" disabled={createMut.isPending || createAgentMut.isPending}>
                  {mode === 'agent' ? (createAgentMut.isPending ? 'Creating…' : 'Create & show manifest') : createMut.isPending ? 'Connecting...' : 'Add Cluster'}
                </button>
                <button type="button" className="btn-secondary" onClick={closeForm}>
                  Cancel
                </button>
              </div>
            </form>
            )}
          </div>
        )}

        {/* Cluster grid */}
        {isLoading ? (
          <div className="text-center py-20 text-slate-500">Loading clusters...</div>
        ) : clusters.length === 0 ? (
          <div className="text-center py-20">
            <Server size={40} className="text-slate-700 mx-auto mb-4" />
            <p className="text-slate-400 font-medium">No clusters yet</p>
            <p className="text-slate-600 text-sm mt-1">Add a k3s or RKE2 cluster to get started</p>
            <button className="btn-primary mt-4 admin-only" onClick={() => setShowForm(true)}>
              <Plus size={14} /> Add your first cluster
            </button>
          </div>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
            {clusters.map((c) => {
              const behind = c.versions_behind ?? 0
              return (
                <div
                  key={c.id}
                  className="card-hover group relative flex flex-col"
                  onClick={() => navigate(`/clusters/${c.id}`)}
                >
                  {/* Header */}
                  <div className="flex items-start justify-between mb-4">
                    <div className="flex items-center gap-3 min-w-0">
                      <div className={`w-9 h-9 rounded-xl flex items-center justify-center flex-shrink-0 ${
                        c.status === 'connected' ? 'bg-emerald-900/30 border border-emerald-700/40' :
                        c.status === 'error' ? 'bg-red-900/30 border border-red-700/40' :
                        'bg-slate-800 border border-slate-700'
                      }`}>
                        {c.status === 'connected' ? <Wifi size={16} className="text-emerald-400" /> :
                         c.status === 'error' ? <WifiOff size={16} className="text-red-400" /> :
                         <WifiOff size={16} className="text-slate-500" />}
                      </div>
                      <div className="min-w-0">
                        <p className="font-semibold text-white truncate">{c.name}</p>
                        <p className="text-xs text-slate-500 font-mono truncate">
                          {c.mode === 'agent' ? (c.agent ? `via agent · ${c.agent.remote_addr}` : 'agent not connected') : c.api_endpoint}
                          {c.stale && c.status !== 'disconnected' && c.current_version && <span className="ml-1.5 not-italic text-amber-400" title={c.last_error}>· last known state</span>}
                        </p>
                      </div>
                    </div>
                    <button
                      className="admin-only opacity-0 group-hover:opacity-100 transition-opacity text-slate-600 hover:text-red-400 p-1 -mr-1 flex-shrink-0"
                      onClick={(e) => {
                        e.stopPropagation()
                        if (confirm(`Delete "${c.name}"?`)) deleteMut.mutate(c.id)
                      }}
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>

                  {/* Version info */}
                  <div className="rounded-xl bg-[#0d1117] border border-[#1f2937] p-3 mb-4">
                    <div className="flex items-center justify-between mb-1">
                      <DistroBadge distro={c.distro} />
                      {behind > 0 && (
                        <span className={`text-xs font-medium px-1.5 py-0.5 rounded ${
                          behind >= 3 ? 'text-red-400 bg-red-900/20' : 'text-amber-400 bg-amber-900/20'
                        }`}>
                          {behind} minor{behind > 1 ? 's' : ''} behind
                        </span>
                      )}
                      {behind === 0 && c.current_version && (
                        <span className="text-xs text-emerald-400">Up to date</span>
                      )}
                    </div>
                    <p className="font-mono text-sm text-blue-400">
                      {c.current_version || <span className="text-slate-600">—</span>}
                    </p>
                    {c.latest_stable && (
                      <p className="text-xs text-slate-600 mt-1 font-mono">{distroMeta(c.distro).label} stable: {shortVersion(c.latest_stable)}</p>
                    )}
                  </div>

                  {/* Node stats */}
                  {c.node_count > 0 && (
                    <div className="flex gap-3 mb-4">
                      <div className="flex-1 rounded-lg bg-[#0d1117] border border-[#1f2937] p-2.5 text-center">
                        <p className="text-lg font-bold text-white">{c.node_count}</p>
                        <p className="text-xs text-slate-500">Nodes</p>
                      </div>
                      <div className="flex-1 rounded-lg bg-[#0d1117] border border-[#1f2937] p-2.5 text-center">
                        <div className="flex items-center justify-center gap-1">
                          <Cpu size={12} className="text-slate-500" />
                          <p className="text-xs text-slate-500">Ready</p>
                        </div>
                        <p className="text-sm font-semibold text-slate-300">{c.ready_count}/{c.node_count}</p>
                      </div>
                      <div className="flex-1 rounded-lg bg-[#0d1117] border border-[#1f2937] p-2.5 text-center">
                        <div className="flex items-center justify-center gap-1">
                          <HardDrive size={12} className="text-slate-500" />
                          <p className="text-xs text-slate-500">Pods</p>
                        </div>
                        <p className="text-sm font-semibold text-slate-300">{c.pod_count}</p>
                      </div>
                    </div>
                  )}

                  {/* Footer */}
                  <div className="mt-auto flex items-center justify-between">
                    <span className={`text-xs px-2 py-1 rounded-full font-medium ${
                      c.status === 'connected' ? 'bg-emerald-900/20 text-emerald-400' :
                      c.status === 'error' ? 'bg-red-900/20 text-red-400' :
                      'bg-slate-800 text-slate-500'
                    }`}>
                      {c.status}
                    </span>
                    <span className="text-xs text-slate-600 group-hover:text-indigo-400 transition-colors flex items-center gap-1">
                      View details <ArrowRight size={12} />
                    </span>
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </div>
    </Layout>
  )
}

function StatCard({ label, value, icon, color = 'slate', mono = false }: {
  label: string
  value: string | number
  icon: React.ReactNode
  color?: string
  mono?: boolean
}) {
  const colorMap: Record<string, string> = {
    slate: 'text-slate-400',
    emerald: 'text-emerald-400',
    amber: 'text-amber-400',
    red: 'text-red-400',
    indigo: 'text-indigo-400',
  }
  return (
    <div className="card-sm flex items-center gap-3">
      <div className={`${colorMap[color]} flex-shrink-0`}>{icon}</div>
      <div className="min-w-0">
        <p className="text-xs text-slate-500">{label}</p>
        <p className={`font-semibold text-white truncate ${mono ? 'font-mono text-xs mt-0.5' : 'text-lg'}`}>{value}</p>
      </div>
    </div>
  )
}
