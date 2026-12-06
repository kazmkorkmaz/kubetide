import { CheckCircle2, XCircle, AlertTriangle, Shield } from 'lucide-react'
import type { PreflightCheck } from '../api/types'

interface Props {
  checks: PreflightCheck[]
  passed: boolean
  summary: string
}

const icons = {
  pass: <CheckCircle2 size={14} className="text-emerald-400 flex-shrink-0" />,
  fail: <XCircle size={14} className="text-red-400 flex-shrink-0" />,
  warn: <AlertTriangle size={14} className="text-amber-400 flex-shrink-0" />,
}

const rowCls = {
  pass: 'border-l-2 border-emerald-700/60',
  fail: 'border-l-2 border-red-700/60',
  warn: 'border-l-2 border-amber-700/60',
}

export function PreflightCard({ checks, passed, summary }: Props) {
  return (
    <div className={`card ${passed ? 'border-emerald-800/40' : 'border-amber-800/40'}`}>
      <div className="flex items-center justify-between mb-5">
        <div className="flex items-center gap-2">
          <Shield size={16} className={passed ? 'text-emerald-400' : 'text-amber-400'} />
          <h3 className="font-semibold text-white">Pre-flight Checks</h3>
        </div>
        <span className={`text-sm font-medium ${passed ? 'text-emerald-400' : 'text-amber-400'}`}>
          {summary}
        </span>
      </div>
      <div className="space-y-2">
        {checks.map((check) => (
          <div key={check.name} className={`flex items-start gap-3 p-3 rounded-xl bg-[#0d1117] ${rowCls[check.status]}`}>
            {icons[check.status]}
            <div className="flex-1 min-w-0">
              <p className="text-sm font-medium text-slate-200">{check.name}</p>
              <p className="text-xs text-slate-500 mt-0.5">{check.message}</p>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
