import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Package, Download, FileText, AlertTriangle, Copy, Check } from 'lucide-react'
import { Layout, PageHeader } from '../components/Layout'
import { generateBundle, bundleDownloadURL } from '../api/client'
import type { BundleResult } from '../api/types'

const BUNDLE_TYPES = [
  { value: 'hauler', label: 'Hauler', desc: 'Rancher Hauler YAML manifest' },
  { value: 'crane_script', label: 'crane', desc: 'Shell script using crane' },
  { value: 'skopeo_script', label: 'skopeo', desc: 'Shell script using skopeo (multi-arch)' },
  { value: 'image_list', label: 'Image List', desc: 'Plain text image list' },
  { value: 'kdm_info', label: 'KDM Info', desc: 'Download links & guidance' },
]

const ARCH_OPTIONS = [
  { value: 'amd64', label: 'amd64 (x86_64)' },
  { value: 'arm64', label: 'arm64 (aarch64)' },
]

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    await navigator.clipboard.writeText(text)
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }
  return (
    <button onClick={copy} className="flex items-center gap-1.5 text-xs text-slate-400 hover:text-slate-200 transition-colors px-2 py-1 rounded-lg hover:bg-[#1f2937]">
      {copied ? <Check size={12} className="text-emerald-400" /> : <Copy size={12} />}
      {copied ? 'Copied' : 'Copy'}
    </button>
  )
}

export function BundlePage() {
  const [version, setVersion] = useState('')
  const [bundleType, setBundleType] = useState('hauler')
  const [arch, setArch] = useState('amd64')
  const [registry, setRegistry] = useState('')
  const [submitted, setSubmitted] = useState(false)

  const { data: bundle, isFetching, error } = useQuery<BundleResult>({
    queryKey: ['bundle', version, bundleType, registry, arch],
    queryFn: () => generateBundle(version, bundleType, registry, arch),
    enabled: submitted && version !== '',
    retry: false,
  })

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setSubmitted(true)
  }

  const downloadURL = version ? bundleDownloadURL(version, bundleType, registry, arch) : ''

  return (
    <Layout>
      <PageHeader
        title="Offline Bundle Generator"
        subtitle="Generate scripts and manifests for air-gapped RKE2 deployments"
      />
      <div className="p-8 max-w-4xl mx-auto space-y-6">
        {/* Config form */}
        <div className="card">
          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="grid grid-cols-2 gap-4">
              <div>
                <label className="label">RKE2 Version</label>
                <input
                  className="input"
                  placeholder="e.g. v1.31.0+rke2r1"
                  value={version}
                  onChange={e => { setVersion(e.target.value); setSubmitted(false) }}
                  required
                />
              </div>
              <div>
                <label className="label">Architecture</label>
                <select
                  className="input"
                  value={arch}
                  onChange={e => { setArch(e.target.value); setSubmitted(false) }}
                >
                  {ARCH_OPTIONS.map(o => (
                    <option key={o.value} value={o.value}>{o.label}</option>
                  ))}
                </select>
              </div>
            </div>

            <div>
              <label className="label">Target Registry (optional)</label>
              <input
                className="input"
                placeholder="e.g. registry.company.com/rancher"
                value={registry}
                onChange={e => { setRegistry(e.target.value); setSubmitted(false) }}
              />
              <p className="text-xs text-slate-500 mt-1">Leave empty to use Docker Hub image paths</p>
            </div>

            {/* Bundle type selector */}
            <div>
              <label className="label">Output Format</label>
              <div className="grid grid-cols-5 gap-2 mt-1">
                {BUNDLE_TYPES.map(t => (
                  <button
                    key={t.value}
                    type="button"
                    onClick={() => { setBundleType(t.value); setSubmitted(false) }}
                    className={`p-2.5 rounded-xl border text-left transition-all ${
                      bundleType === t.value
                        ? 'border-indigo-600/50 bg-indigo-600/10 text-indigo-300'
                        : 'border-[#1f2937] bg-[#111827] text-slate-400 hover:border-[#374151] hover:text-slate-300'
                    }`}
                  >
                    <p className="text-xs font-semibold">{t.label}</p>
                    <p className="text-[10px] mt-0.5 opacity-70">{t.desc}</p>
                  </button>
                ))}
              </div>
            </div>

            <button type="submit" className="btn btn-primary w-full" disabled={isFetching}>
              {isFetching ? 'Generating...' : 'Generate Bundle'}
            </button>
          </form>
        </div>

        {error && (
          <div className="flex items-center gap-3 p-4 rounded-xl bg-red-900/20 border border-red-800/50 text-red-400 text-sm">
            <AlertTriangle size={16} />
            {(error as Error).message || 'Failed to generate bundle'}
          </div>
        )}

        {bundle && (
          <div className="space-y-4">
            {/* Stats */}
            <div className="grid grid-cols-3 gap-4">
              <div className="card-sm text-center">
                <p className="text-2xl font-bold text-indigo-400">{bundle.image_count}</p>
                <p className="text-xs text-slate-500 mt-0.5">Images</p>
              </div>
              <div className="card-sm text-center">
                <p className="text-sm font-semibold text-slate-300">{version}</p>
                <p className="text-xs text-slate-500 mt-0.5">Version</p>
              </div>
              <div className="card-sm text-center">
                <p className="text-sm font-semibold text-slate-300 uppercase">{arch}</p>
                <p className="text-xs text-slate-500 mt-0.5">Architecture</p>
              </div>
            </div>

            {/* Download URLs from bundle result */}
            {bundle.download_urls && bundle.download_urls.length > 0 && (
              <div className="card">
                <h3 className="text-sm font-semibold text-slate-300 mb-3 flex items-center gap-2">
                  <Download size={14} />
                  GitHub Release Downloads
                </h3>
                <div className="space-y-2">
                  {bundle.download_urls.map((d, i) => (
                    <div key={i} className="flex items-center justify-between gap-3 px-3 py-2 rounded-lg bg-[#111827] border border-[#1f2937]">
                      <span className="text-xs text-slate-400 font-medium">{d.label}</span>
                      <span className="text-xs text-slate-500 font-mono truncate flex-1 text-right">{d.url}</span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Content viewer */}
            {bundle.content && (
              <div className="card">
                <div className="flex items-center justify-between mb-3">
                  <h3 className="text-sm font-semibold text-slate-300 flex items-center gap-2">
                    <FileText size={14} />
                    {BUNDLE_TYPES.find(t => t.value === bundleType)?.label} Output
                  </h3>
                  <div className="flex items-center gap-2">
                    <CopyButton text={bundle.content} />
                    <a
                      href={downloadURL}
                      download={bundle.filename}
                      className="flex items-center gap-1.5 text-xs text-indigo-400 hover:text-indigo-300 transition-colors px-2 py-1 rounded-lg hover:bg-indigo-900/20 border border-indigo-800/40"
                    >
                      <Download size={12} />
                      Download
                    </a>
                  </div>
                </div>
                <pre className="log-line text-xs text-slate-300 overflow-auto max-h-96 p-4 bg-[#07090f] rounded-lg border border-[#1f2937]">
                  {bundle.content}
                </pre>
              </div>
            )}
          </div>
        )}

        {!bundle && !error && !isFetching && (
          <div className="text-center py-16 text-slate-500">
            <Package size={36} className="mx-auto mb-3 opacity-30" />
            <p className="text-sm">Configure options above to generate your offline bundle</p>
            <p className="text-xs mt-1 opacity-60">Supports Hauler, crane, skopeo, and plain image lists</p>
          </div>
        )}
      </div>
    </Layout>
  )
}
