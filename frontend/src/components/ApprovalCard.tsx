import { useState } from 'react'
import type { ActionView } from '../lib/types'
import { formatTaipei } from '../lib/time'

interface Props {
  action: ActionView
  busy: boolean
  onApprove: () => void
  onReject: (reason: string) => void
}

export default function ApprovalCard({ action, busy, onApprove, onReject }: Props) {
  const [expanded, setExpanded] = useState(false)
  const [rejecting, setRejecting] = useState(false)
  const [reason, setReason] = useState('')
  const title = action.tool === 'schedule_post' ? '排程提醒' : '取消排程'
  const lines = action.post_content.split('\n')
  const long = lines.length > 6

  return (
    <div className="max-w-[90%] rounded-2xl border-2 border-[#0a66c2]/30 bg-white p-4 shadow-sm">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-semibold text-[#0a66c2]">需要你同意：{title}</span>
        {action.tool === 'schedule_post' && action.publish_at && (
          <span className="text-sm font-medium text-slate-800">{formatTaipei(action.publish_at)}</span>
        )}
      </div>
      {action.post_content && (
        <div className="mt-3 rounded-lg bg-slate-50 p-3 text-sm text-slate-700 whitespace-pre-wrap">
          {expanded || !long ? action.post_content : lines.slice(0, 6).join('\n') + '…'}
          {long && (
            <button type="button" className="mt-1 block text-xs text-[#0a66c2]" onClick={() => setExpanded((v) => !v)}>
              {expanded ? '收合' : '展開全文'}
            </button>
          )}
        </div>
      )}
      {action.tool === 'schedule_post' && (
        <p className="mt-2 text-xs text-slate-500">時間到會提醒你發文，不會自動發出去。</p>
      )}

      {action.status === 'pending' ? (
        rejecting ? (
          <form
            className="mt-3 flex gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              onReject(reason)
            }}
          >
            <input
              autoFocus
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="理由（可不填），例如：改成下午三點"
              className="flex-1 rounded-lg border border-slate-300 px-3 py-1.5 text-sm focus:outline-none focus:ring-2 focus:ring-[#0a66c2]"
            />
            <button type="submit" disabled={busy} className="rounded-lg bg-slate-800 px-3 py-1.5 text-sm text-white disabled:opacity-50">
              送出拒絕
            </button>
            <button type="button" onClick={() => setRejecting(false)} className="px-2 text-sm text-slate-500">
              取消
            </button>
          </form>
        ) : (
          <div className="mt-3 flex gap-2">
            <button
              type="button"
              disabled={busy}
              onClick={onApprove}
              className="rounded-full bg-[#0a66c2] px-5 py-1.5 text-sm font-semibold text-white hover:bg-[#004182] disabled:opacity-50"
            >
              同意
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => setRejecting(true)}
              className="rounded-full border border-slate-300 px-5 py-1.5 text-sm text-slate-700 hover:bg-slate-50 disabled:opacity-50"
            >
              拒絕
            </button>
          </div>
        )
      ) : (
        <p className={`mt-3 text-sm font-medium ${action.status === 'approved' ? 'text-emerald-700' : 'text-slate-500'}`}>
          {action.status === 'approved' ? '✓ 已同意' : `✕ 已拒絕${action.reject_reason ? `（${action.reject_reason}）` : ''}`}
        </p>
      )}
    </div>
  )
}
