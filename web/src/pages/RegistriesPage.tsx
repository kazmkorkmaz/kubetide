import { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  Database, Plus, Trash2, CheckCircle, XCircle, AlertTriangle, ChevronDown, ChevronUp,
  Loader2, Shield, ShieldOff, Server, ArrowRight, Globe,
} from 'lucide-react'
import { Layout, PageHeader } from '../components/Layout'
import { getRegistries, createRegistry, deleteRegistry, checkRegistry, getClusters, getClusterMirrors } from '../api/client'
import type { Registry, RegistryCheckResult, Cluster, RegistryMirror } from '../api/types'

// ── Add Registry Form ────────────────────────────────────────────────────────

function AddRegistryForm({ onClose, prefill }: { onClose: () => void; prefill?: { name: string; url: string } }) {
  const qc = useQueryClient()
  const [form, setForm] = useState({
    name: prefill?.name ?? '',
    url: prefill?.url ?? '',
    username: '',
    password: '',
    insecure: false,
  })

  const { mutate, isPending, error } = useMutation({
    mutationFn: () => createRegistry(form),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['registries'] })
      onClose()
    },
  })

  return (
    <div className="card mb-6">
      <h3 className="text-sm font-semibold text-slate-200 mb-4">Add Registry</h3>
      <div className="space-y-3">
        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="label">Name</label>
            <input className="input" placeholder="Production Registry" value={form.name} onChange={e => setForm(f => ({ ...f, name: e.target.value }))} />
          </div>
          <div>
            <label className="label">URL</label>
            <input className="input" placeholder="registry.company.com" value={form.url} onChange={e => setForm(f => ({ ...f, url: e.target.value }))} />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="label">Username (optional)</label>
            <input className="input" placeholder="admin" value={form.username} onChange={e => setForm(f => ({ ...f, username: e.target.value }))} />
          </div>
          <div>
            <label className="label">Password (optional)</label>
            <input className="input" type="password" placeholder="••••••••" value={form.password} onChange={e => setForm(f => ({ ...f, password: e.target.value }))} />
          </div>
        </div>
        <div className="flex items-center gap-3 p-3 rounded-xl bg-[#111827] border border-[#1f2937]">
          <input
            type="checkbox"
            id="insecure"
            checked={form.insecure}
            onChange={e => setForm(f => ({ ...f, insecure: e.target.checked }))}
            className="w-4 h-4 rounded accent-indigo-500"
          />
          <label htmlFor="insecure" className="text-sm text-slate-300 cursor-pointer select-none">
            Skip TLS verification (insecure)
          </label>
        </div>
        {error && <p className="text-xs text-red-400">{(error as Error).message || 'Failed to add registry'}</p>}
        <div className="flex gap-2 justify-end">
          <button className="btn btn-secondary" onClick={onClose}>Cancel</button>
          <button className="btn btn-primary" disabled={isPending || !form.name || !form.url} onClick={() => mutate()}>
            {isPending ? 'Adding...' : 'Add Registry'}
          </button>
        </div>
      </div>
    </div>
  )
}

// ── Image Check Panel ────────────────────────────────────────────────────────

function CheckPanel({ registry }: { registry: Registry }) {
  const [expanded, setExpanded] = useState(false)
  const [version, setVersion] = useState('')
  const [arch, setArch] = useState('amd64')
  const [submitted, setSubmitted] = useState(false)

  const { data, isFetching, error } = useQuery<RegistryCheckResult>({
    queryKey: ['registry-check', registry.id, version, arch],
    queryFn: () => checkRegistry(registry.id, version, arch),
    enabled: submitted && version !== '',
    retry: false,
  })

  return (
    <div className="mt-3 border-t border-[#1f2937] pt-3">
      <button
        className="flex items-center gap-2 text-xs text-slate-400 hover:text-slate-200 transition-colors"
        onClick={() => setExpanded(v => !v)}
      >
        {expanded ? <ChevronUp size={12} /> : <ChevronDown size={12} />}
        Pre-flight Image Check
      </button>

      {expanded && (
        <div className="mt-3 space-y-3">
          <div className="flex gap-2">
            <input
              className="input flex-1 text-xs"
              placeholder="Version e.g. v1.31.0+rke2r1"
              value={version}
              onChange={e => { setVersion(e.target.value); setSubmitted(false) }}
            />
            <select className="input w-32 text-xs" value={arch} onChange={e => { setArch(e.target.value); setSubmitted(false) }}>
              <option value="amd64">amd64</option>
              <option value="arm64">arm64</option>
            </select>
            <button
              className="btn btn-primary text-xs px-3 flex-shrink-0"
              disabled={isFetching || !version}
              onClick={() => setSubmitted(true)}
            >
              {isFetching ? <Loader2 size={12} className="animate-spin" /> : 'Check'}
            </button>
          </div>

          {error && (
            <div className="flex items-center gap-2 text-xs text-red-400 p-2 bg-red-900/10 rounded-lg border border-red-800/40">
              <AlertTriangle size={12} />
              {(error as Error).message || 'Check failed'}
            </div>
          )}

          {data && (
            <div className="space-y-2">
              <div className="grid grid-cols-4 gap-2">
                <div className="text-center p-2 rounded-lg bg-[#111827] border border-[#1f2937]">
                  <p className="text-sm font-bold text-slate-200">{data.total_images}</p>
                  <p className="text-[10px] text-slate-500">Total</p>
                </div>
                <div className="text-center p-2 rounded-lg bg-emerald-900/10 border border-emerald-800/30">
                  <p className="text-sm font-bold text-emerald-400">{data.present}</p>
                  <p className="text-[10px] text-slate-500">Present</p>
                </div>
                <div className="text-center p-2 rounded-lg bg-red-900/10 border border-red-800/30">
                  <p className="text-sm font-bold text-red-400">{data.missing}</p>
                  <p className="text-[10px] text-slate-500">Missing</p>
                </div>
                <div className="text-center p-2 rounded-lg bg-yellow-900/10 border border-yellow-800/30">
                  <p className="text-sm font-bold text-yellow-400">{data.errors}</p>
                  <p className="text-[10px] text-slate-500">Errors</p>
                </div>
              </div>
              <div className="max-h-64 overflow-y-auto space-y-1 pr-1">
                {[...data.images]
                  .sort((a, b) => (a.exists === b.exists ? 0 : a.exists ? 1 : -1))
                  .map((img, i) => (
                    <div
                      key={i}
                      className={`flex items-center gap-2 px-2 py-1.5 rounded-lg text-xs ${
                        img.exists ? 'bg-emerald-900/5 border border-emerald-900/20'
                        : img.error ? 'bg-yellow-900/10 border border-yellow-800/30'
                        : 'bg-red-900/10 border border-red-800/30'
                      }`}
                    >
                      {img.exists
                        ? <CheckCircle size={11} className="text-emerald-400 flex-shrink-0" />
                        : img.error
                        ? <AlertTriangle size={11} className="text-yellow-400 flex-shrink-0" />
                        : <XCircle size={11} className="text-red-400 flex-shrink-0" />
                      }
                      <span className={`font-mono truncate flex-1 ${img.exists ? 'text-slate-400' : 'text-slate-300'}`}>
                        {img.image}
                      </span>
                      {img.error && <span className="text-yellow-400/70 text-[10px] flex-shrink-0 max-w-32 truncate">{img.error}</span>}
                    </div>
                  ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

// ── Registry Card ────────────────────────────────────────────────────────────

function RegistryCard({ registry }: { registry: Registry }) {
  const qc = useQueryClient()
  const { mutate: remove, isPending } = useMutation({
    mutationFn: () => deleteRegistry(registry.id),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['registries'] }),
  })

  return (
    <div className="card">
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-start gap-3">
          <div className="w-9 h-9 rounded-xl bg-indigo-600/15 border border-indigo-600/20 flex items-center justify-center flex-shrink-0">
            <Database size={16} className="text-indigo-400" />
          </div>
          <div>
            <p className="text-sm font-semibold text-slate-200">{registry.name}</p>
            <p className="text-xs text-slate-500 font-mono mt-0.5">{registry.url}</p>
            <div className="flex items-center gap-2 mt-1.5">
              {registry.username && (
                <span className="text-[10px] text-slate-500 bg-[#1f2937] px-2 py-0.5 rounded-full">{registry.username}</span>
              )}
              {registry.insecure ? (
                <span className="flex items-center gap-1 text-[10px] text-yellow-400 bg-yellow-900/20 border border-yellow-800/40 px-2 py-0.5 rounded-full">
                  <ShieldOff size={9} /> Insecure TLS
                </span>
              ) : (
                <span className="flex items-center gap-1 text-[10px] text-emerald-400 bg-emerald-900/10 border border-emerald-800/30 px-2 py-0.5 rounded-full">
                  <Shield size={9} /> TLS Verified
                </span>
              )}
            </div>
          </div>
        </div>
        <button
          onClick={() => remove()}
          disabled={isPending}
          className="admin-only text-slate-500 hover:text-red-400 transition-colors p-1.5 rounded-lg hover:bg-red-900/10"
        >
          {isPending ? <Loader2 size={14} className="animate-spin" /> : <Trash2 size={14} />}
        </button>
      </div>
      <CheckPanel registry={registry} />
    </div>
  )
}

// ── Cluster Mirrors Panel ────────────────────────────────────────────────────

function ClusterMirrorsPanel({ onAddRegistry }: { onAddRegistry: (url: string, name: string) => void }) {
  const [selectedClusterId, setSelectedClusterId] = useState('')

  const { data: clusters = [] } = useQuery<Cluster[]>({
    queryKey: ['clusters'],
    queryFn: getClusters,
  })

  const { data: mirrors, isFetching, error } = useQuery<RegistryMirror[]>({
    queryKey: ['cluster-mirrors', selectedClusterId],
    queryFn: () => getClusterMirrors(selectedClusterId),
    enabled: selectedClusterId !== '',
    retry: false,
  })

  const connectedClusters = clusters.filter(c => c.status === 'connected')

  return (
    <div className="card mb-6">
      <div className="flex items-center gap-2 mb-4">
        <Server size={15} className="text-indigo-400" />
        <h3 className="text-sm font-semibold text-slate-200">Cluster Registry Mirrors</h3>
        <span className="text-[10px] text-slate-500 bg-[#1f2937] px-2 py-0.5 rounded-full ml-auto">From registries.yaml</span>
      </div>

      <div className="mb-3">
        <select
          className="input"
          value={selectedClusterId}
          onChange={e => setSelectedClusterId(e.target.value)}
        >
          <option value="">Select a cluster to inspect mirrors...</option>
          {connectedClusters.map(c => (
            <option key={c.id} value={c.id}>{c.name}</option>
          ))}
        </select>
      </div>

      {isFetching && (
        <div className="flex items-center gap-2 text-xs text-slate-500 py-4 justify-center">
          <Loader2 size={12} className="animate-spin" />
          Fetching mirror config...
        </div>
      )}

      {error && (
        <div className="flex items-center gap-2 text-xs text-red-400 p-3 bg-red-900/10 rounded-lg border border-red-800/40">
          <AlertTriangle size={12} />
          {(error as Error).message || 'Failed to fetch mirrors'}
        </div>
      )}

      {mirrors && mirrors.length === 0 && selectedClusterId && !isFetching && (
        <div className="text-center py-6 text-slate-500">
          <Globe size={22} className="mx-auto mb-2 opacity-30" />
          <p className="text-xs">No mirror configuration found</p>
          <p className="text-[10px] mt-0.5 opacity-60">No <code>rke2-registries</code> ConfigMap in kube-system</p>
        </div>
      )}

      {mirrors && mirrors.length > 0 && (
        <div className="space-y-2">
          {mirrors.map((mirror, i) => (
            <div key={i} className="p-3 rounded-xl bg-[#111827] border border-[#1f2937]">
              <div className="flex items-center gap-2 mb-2">
                <span className="text-xs font-semibold text-slate-300 font-mono">{mirror.source}</span>
                <ArrowRight size={11} className="text-slate-600" />
                <span className="text-[10px] text-slate-500">{mirror.endpoints.length} endpoint{mirror.endpoints.length !== 1 ? 's' : ''}</span>
              </div>
              <div className="space-y-1">
                {mirror.endpoints.map((ep, j) => (
                  <div key={j} className="flex items-center justify-between gap-2">
                    <span className="text-xs text-indigo-300 font-mono">{ep}</span>
                    <button
                      onClick={() => onAddRegistry(ep, `${mirror.source} mirror`)}
                      className="admin-only text-[10px] text-indigo-400 hover:text-indigo-300 border border-indigo-800/40 hover:border-indigo-600/50 px-2 py-0.5 rounded-lg transition-colors whitespace-nowrap"
                    >
                      + Add
                    </button>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      )}

      {!selectedClusterId && (
        <p className="text-xs text-slate-600 text-center py-3">
          Select a connected cluster to discover its configured registry mirrors
        </p>
      )}
    </div>
  )
}

// ── Page ─────────────────────────────────────────────────────────────────────

export function RegistriesPage() {
  const [showAdd, setShowAdd] = useState(false)
  const [addPrefill, setAddPrefill] = useState<{ name: string; url: string } | undefined>()

  const { data: registries = [], isLoading } = useQuery<Registry[]>({
    queryKey: ['registries'],
    queryFn: getRegistries,
  })

  const handleAddFromMirror = (url: string, name: string) => {
    setAddPrefill({ url, name })
    setShowAdd(true)
  }

  return (
    <Layout>
      <PageHeader
        title="Registries"
        subtitle="Manage private container registries and verify RKE2 image availability"
        actions={
          <button className="btn btn-primary admin-only" onClick={() => { setAddPrefill(undefined); setShowAdd(v => !v) }}>
            <Plus size={14} />
            Add Registry
          </button>
        }
      />
      <div className="p-8 max-w-3xl mx-auto">
        {showAdd && (
          <AddRegistryForm
            prefill={addPrefill}
            onClose={() => { setShowAdd(false); setAddPrefill(undefined) }}
          />
        )}

        {/* Cluster mirrors discovery */}
        <ClusterMirrorsPanel onAddRegistry={handleAddFromMirror} />

        {/* Manual registries */}
        <div>
          <h3 className="text-xs font-semibold text-slate-500 uppercase tracking-wider mb-3">Configured Registries</h3>
          {isLoading ? (
            <div className="text-center py-16">
              <Loader2 size={24} className="animate-spin text-slate-500 mx-auto" />
            </div>
          ) : registries.length === 0 ? (
            <div className="text-center py-12 text-slate-500">
              <Database size={36} className="mx-auto mb-3 opacity-30" />
              <p className="text-sm">No registries configured</p>
              <p className="text-xs mt-1 opacity-60">Add a private registry to check image availability before upgrades</p>
            </div>
          ) : (
            <div className="space-y-4">
              {registries.map(r => (
                <RegistryCard key={r.id} registry={r} />
              ))}
            </div>
          )}
        </div>
      </div>
    </Layout>
  )
}
