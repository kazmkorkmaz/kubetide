interface Props {
  status: string
  size?: 'sm' | 'md'
}

const statusConfig: Record<string, { label: string; className: string }> = {
  connected: { label: 'Connected', className: 'bg-green-900/40 text-green-400 border-green-700' },
  disconnected: { label: 'Disconnected', className: 'bg-slate-700 text-slate-400 border-slate-600' },
  error: { label: 'Error', className: 'bg-red-900/40 text-red-400 border-red-700' },
  pending_approval: { label: 'Pending Approval', className: 'bg-yellow-900/40 text-yellow-400 border-yellow-700' },
  approved: { label: 'Approved', className: 'bg-blue-900/40 text-blue-400 border-blue-700' },
  rejected: { label: 'Rejected', className: 'bg-red-900/40 text-red-400 border-red-700' },
  in_progress: { label: 'In Progress', className: 'bg-blue-900/40 text-blue-300 border-blue-600 animate-pulse' },
  completed: { label: 'Completed', className: 'bg-green-900/40 text-green-400 border-green-700' },
  failed: { label: 'Failed', className: 'bg-red-900/40 text-red-400 border-red-700' },
  rolling_back: { label: 'Rolling Back', className: 'bg-orange-900/40 text-orange-400 border-orange-700 animate-pulse' },
  rolled_back: { label: 'Rolled Back', className: 'bg-slate-700 text-slate-400 border-slate-600' },
  pass: { label: 'Pass', className: 'bg-green-900/40 text-green-400 border-green-700' },
  fail: { label: 'Fail', className: 'bg-red-900/40 text-red-400 border-red-700' },
  warn: { label: 'Warn', className: 'bg-yellow-900/40 text-yellow-400 border-yellow-700' },
  Ready: { label: 'Ready', className: 'bg-green-900/40 text-green-400 border-green-700' },
  NotReady: { label: 'NotReady', className: 'bg-red-900/40 text-red-400 border-red-700' },
}

export function StatusBadge({ status, size = 'sm' }: Props) {
  const cfg = statusConfig[status] ?? { label: status, className: 'bg-slate-700 text-slate-400 border-slate-600' }
  const sizeClass = size === 'sm' ? 'text-xs px-2 py-0.5' : 'text-sm px-3 py-1'
  return (
    <span className={`inline-flex items-center rounded-full border font-medium ${sizeClass} ${cfg.className}`}>
      {cfg.label}
    </span>
  )
}
