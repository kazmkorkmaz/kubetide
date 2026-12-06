import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { GitBranch, AlertTriangle, CheckCircle, ChevronRight, Info, Server } from 'lucide-react'
import { Layout, PageHeader } from '../components/Layout'
import { calculatePlan, getClusters } from '../api/client'
import type { UpgradePlan, Cluster } from '../api/types'

const riskColors = {
  low: 'text-emerald-400 bg-emerald-900/20 border-emerald-800',
  medium: 'text-yellow-400 bg-yellow-900/20 border-yellow-800',
  high: 'text-red-400 bg-red-900/20 border-red-800',
}

const riskLabels = { low: 'Low Risk', medium: 'Medium Risk', high: 'High Risk' }

function StepCard({ step, index, rancherBefore }: {
  step: { from: string; to: string; risk: 'low' | 'medium' | 'high'; notes: string[] }
  index: number
  rancherBefore?: { required_version: string; reason: string }
}) {
  return (
    <div className="relative">
      {rancherBefore && (
        <div className="mb-2 flex items-start gap-2 px-4 py-3 rounded-xl bg-orange-900/20 border border-orange-800/50 text-sm text-orange-300">
          <AlertTriangle size={14} className="mt-0.5 flex-shrink-0 text-orange-400" />
          <div>
            <span className="font-semibold text-orange-400">Rancher upgrade required before this step</span>
            <p className="text-orange-300/80 mt-0.5">{rancherBefore.reason} → upgrade Rancher to {rancherBefore.required_version} first</p>
          </div>
        </div>
      )}
      <div className={`flex items-start gap-4 p-4 rounded-xl border ${riskColors[step.risk]}`}>
        <div className="flex-shrink-0 w-7 h-7 rounded-full bg-[#1f2937] border border-[#374151] flex items-center justify-center text-xs font-bold text-slate-400">
          {index + 1}
        </div>
        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-3 flex-wrap">
            <div className="flex items-center gap-2 font-mono text-sm font-semibold">
              <span className="text-slate-300">{step.from}</span>
              <ChevronRight size={14} className="text-slate-500" />
              <span className="text-white">{step.to}</span>
            </div>
            <span className={`text-xs px-2 py-0.5 rounded-full border ${riskColors[step.risk]}`}>
              {riskLabels[step.risk]}
            </span>
          </div>
          {step.notes.length > 0 && (
            <ul className="mt-2 space-y-1">
              {step.notes.map((note, i) => (
                <li key={i} className="flex items-start gap-1.5 text-xs text-slate-400">
                  <Info size={11} className="mt-0.5 flex-shrink-0 text-slate-500" />
                  {note}
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </div>
  )
}

export function PlannerPage() {
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [rancherManaged, setRancherManaged] = useState(false)
  const [rancherVersion, setRancherVersion] = useState('')
  const [submitted, setSubmitted] = useState(false)
  const [selectedClusterId, setSelectedClusterId] = useState('')

  const { data: clusters = [] } = useQuery<Cluster[]>({
    queryKey: ['clusters'],
    queryFn: getClusters,
  })

  const { data: plan, isFetching, error } = useQuery<UpgradePlan>({
    queryKey: ['plan', from, to, rancherManaged, rancherVersion],
    queryFn: () => calculatePlan(from, to, rancherManaged, rancherVersion),
    enabled: submitted && from !== '' && to !== '',
    retry: false,
  })

  const handleClusterSelect = (clusterId: string) => {
    setSelectedClusterId(clusterId)
    setSubmitted(false)
    if (!clusterId) return
    const cluster = clusters.find(c => c.id === clusterId)
    if (cluster?.current_version) {
      setFrom(cluster.current_version)
    }
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setSubmitted(true)
  }

  const connectedClusters = clusters.filter(c => c.status === 'connected')

  return (
    <Layout>
      <PageHeader
        title="Version Path Planner"
        subtitle="Calculate the safest upgrade path between RKE2 versions"
      />
      <div className="p-8 max-w-3xl mx-auto">
        <div className="card mb-6">
          <form onSubmit={handleSubmit} className="space-y-4">
            {/* Cluster selector */}
            {connectedClusters.length > 0 && (
              <div>
                <label className="label">Select Cluster (optional)</label>
                <div className="relative">
                  <Server size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-slate-500 pointer-events-none" />
                  <select
                    className="input pl-8"
                    value={selectedClusterId}
                    onChange={e => handleClusterSelect(e.target.value)}
                  >
                    <option value="">— enter versions manually —</option>
                    {connectedClusters.map(c => (
                      <option key={c.id} value={c.id}>
                        {c.name} {c.current_version ? `(${c.current_version})` : ''}
                      </option>
                    ))}
                  </select>
                </div>
                {selectedClusterId && (
                  <p className="text-xs text-indigo-400 mt-1">Current version auto-filled from cluster</p>
                )}
              </div>
            )}

            <div className="grid grid-cols-2 gap-4">
              <div>
                <label className="label">Current Version</label>
                <input
                  className="input"
                  placeholder="e.g. v1.27.3+rke2r1"
                  value={from}
                  onChange={e => { setFrom(e.target.value); setSubmitted(false) }}
                  required
                />
              </div>
              <div>
                <label className="label">Target Version</label>
                <input
                  className="input"
                  placeholder="e.g. v1.31.0+rke2r1"
                  value={to}
                  onChange={e => { setTo(e.target.value); setSubmitted(false) }}
                  required
                />
              </div>
            </div>

            <div className="flex items-center gap-3 p-3 rounded-xl bg-[#111827] border border-[#1f2937]">
              <input
                type="checkbox"
                id="rancher"
                checked={rancherManaged}
                onChange={e => { setRancherManaged(e.target.checked); setSubmitted(false) }}
                className="w-4 h-4 rounded accent-indigo-500"
              />
              <label htmlFor="rancher" className="text-sm text-slate-300 cursor-pointer select-none">
                Cluster is managed by Rancher
              </label>
            </div>

            {rancherManaged && (
              <div>
                <label className="label">Rancher Version (optional)</label>
                <input
                  className="input"
                  placeholder="e.g. v2.9.0"
                  value={rancherVersion}
                  onChange={e => { setRancherVersion(e.target.value); setSubmitted(false) }}
                />
                <p className="text-xs text-slate-500 mt-1">Provide your current Rancher version to get compatibility warnings</p>
              </div>
            )}

            <button type="submit" className="btn btn-primary w-full" disabled={isFetching}>
              {isFetching ? 'Calculating...' : 'Calculate Upgrade Path'}
            </button>
          </form>
        </div>

        {error && (
          <div className="flex items-center gap-3 p-4 rounded-xl bg-red-900/20 border border-red-800/50 text-red-400 text-sm mb-6">
            <AlertTriangle size={16} />
            {(error as Error).message || 'Failed to calculate upgrade path'}
          </div>
        )}

        {plan && (
          <div className="space-y-4">
            <div className={`p-4 rounded-xl border ${plan.feasible ? 'bg-emerald-900/10 border-emerald-800/40' : 'bg-red-900/10 border-red-800/40'}`}>
              <div className="flex items-center gap-3">
                {plan.feasible
                  ? <CheckCircle size={18} className="text-emerald-400 flex-shrink-0" />
                  : <AlertTriangle size={18} className="text-red-400 flex-shrink-0" />
                }
                <div>
                  <p className={`font-semibold text-sm ${plan.feasible ? 'text-emerald-400' : 'text-red-400'}`}>
                    {plan.feasible ? `Upgrade path found — ${plan.total_steps} step${plan.total_steps !== 1 ? 's' : ''}` : 'Upgrade path not feasible'}
                  </p>
                  <p className="text-xs text-slate-400 mt-0.5 font-mono">{plan.from} → {plan.to}</p>
                </div>
              </div>
            </div>

            {plan.warnings.length > 0 && (
              <div className="space-y-2">
                {plan.warnings.map((w, i) => (
                  <div key={i} className="flex items-start gap-2 px-4 py-3 rounded-xl bg-yellow-900/10 border border-yellow-800/40 text-sm text-yellow-300">
                    <AlertTriangle size={14} className="mt-0.5 flex-shrink-0 text-yellow-400" />
                    {w}
                  </div>
                ))}
              </div>
            )}

            {plan.steps.length > 0 && (
              <div className="space-y-2">
                <h3 className="text-sm font-semibold text-slate-400 uppercase tracking-wider px-1">Upgrade Steps</h3>
                {plan.steps.map((step, i) => {
                  const rancherBefore = plan.rancher_upgrades?.find(r => r.before_step === i)
                  return <StepCard key={i} step={step} index={i} rancherBefore={rancherBefore} />
                })}
              </div>
            )}

            <button onClick={() => setSubmitted(false)} className="btn btn-secondary w-full">Plan Another Upgrade</button>
          </div>
        )}

        {!plan && !error && !isFetching && (
          <div className="text-center py-16 text-slate-500">
            <GitBranch size={36} className="mx-auto mb-3 opacity-30" />
            <p className="text-sm">Enter version details above to calculate the upgrade path</p>
            <p className="text-xs mt-1 opacity-60">Upgrades follow a 1-minor-version-per-step rule for safety</p>
          </div>
        )}
      </div>
    </Layout>
  )
}
