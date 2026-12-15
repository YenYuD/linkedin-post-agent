import type { PostStatus } from './types'

export const STATUS_LABEL: Record<PostStatus, string> = {
  draft: '草稿',
  scheduled: '已排程',
  notifying: '提醒中',
  notified: '已提醒',
  posted: '已發出',
  failed: '失敗',
}

export const STATUS_STYLE: Record<PostStatus, string> = {
  draft: 'bg-slate-100 text-slate-700',
  scheduled: 'bg-blue-50 text-[#0a66c2]',
  notifying: 'bg-blue-50 text-[#0a66c2]',
  notified: 'bg-amber-100 text-amber-800',
  posted: 'bg-emerald-50 text-emerald-700',
  failed: 'bg-red-50 text-red-700',
}

// Order the posts panel groups by: what needs action first.
export const STATUS_ORDER: PostStatus[] = ['notified', 'notifying', 'scheduled', 'draft', 'failed', 'posted']
