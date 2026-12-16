import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { deletePost, markPosted, retryPost, schedulePost, unschedulePost, updatePost } from '../lib/api'
import { errorText } from '../lib/errors'
import { STATUS_LABEL, STATUS_STYLE } from '../lib/status'
import { formatTaipei, toLocalInput, toRfc3339Taipei } from '../lib/time'
import type { Post } from '../lib/types'
import CardPreview from './CardPreview'
import LinkedInButton from './LinkedInButton'

export default function PostEditor({ post, onClose }: { post: Post; onClose: () => void }) {
  const qc = useQueryClient()
  const editable = post.status === 'draft' || post.status === 'scheduled'
  const [content, setContent] = useState(post.content)
  const [when, setWhen] = useState(() => toLocalInput(post.publish_at ? new Date(post.publish_at) : inOneHour()))

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const m = useMutation({
    mutationFn: async (op: 'schedule' | 'update' | 'unschedule' | 'retry' | 'posted' | 'delete' | 'save') => {
      const changed = content !== post.content
      switch (op) {
        case 'save':
          return updatePost(post.id, { content })
        case 'schedule':
          if (changed) await updatePost(post.id, { content })
          return schedulePost(post.id, toRfc3339Taipei(when))
        case 'update':
          return updatePost(post.id, { ...(changed ? { content } : {}), publish_at: toRfc3339Taipei(when) })
        case 'unschedule':
          return unschedulePost(post.id)
        case 'retry':
          return retryPost(post.id)
        case 'posted':
          return markPosted(post.id)
        case 'delete':
          return deletePost(post.id)
      }
    },
    onSuccess: (_, op) => {
      qc.invalidateQueries({ queryKey: ['posts'] })
      if (op !== 'save') onClose()
    },
  })

  const btn = 'rounded-full px-4 py-1.5 text-sm font-medium disabled:opacity-50'
  const primary = `${btn} bg-[#0a66c2] text-white hover:bg-[#004182]`
  const secondary = `${btn} border border-slate-300 text-slate-700 hover:bg-slate-50`

  return (
    <div className="fixed inset-0 z-40 flex items-center justify-center bg-slate-900/40 p-4" onClick={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="編輯貼文"
        className="w-full max-w-xl rounded-2xl bg-white p-5 shadow-xl max-h-[90vh] overflow-y-auto"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between">
          <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${STATUS_STYLE[post.status]}`}>{STATUS_LABEL[post.status]}</span>
          <button type="button" onClick={onClose} aria-label="關閉" className="text-slate-400 hover:text-slate-700 text-xl leading-none">
            ×
          </button>
        </div>

        {editable ? (
          <textarea
            value={content}
            onChange={(e) => setContent(e.target.value)}
            rows={12}
            aria-label="貼文內容"
            className="mt-3 w-full rounded-lg border border-slate-300 p-3 text-sm leading-relaxed focus:outline-none focus:ring-2 focus:ring-[#0a66c2]"
          />
        ) : (
          <div className="mt-3 rounded-lg bg-slate-50 p-3 text-sm leading-relaxed whitespace-pre-wrap">{post.content}</div>
        )}
        <p className="mt-1 text-right text-xs text-slate-400">{[...content].length} / 3000</p>

        {post.card && <CardPreview key={post.updated_at} postId={post.id} version={post.updated_at} />}

        {editable && (
          <label className="mt-2 flex items-center gap-2 text-sm text-slate-700">
            提醒時間（台灣時間）
            <input
              type="datetime-local"
              value={when}
              onChange={(e) => setWhen(e.target.value)}
              className="rounded-lg border border-slate-300 px-2 py-1"
            />
          </label>
        )}
        {post.publish_at && !editable && <p className="mt-2 text-sm text-slate-600">提醒時間：{formatTaipei(post.publish_at)}</p>}
        {post.status === 'failed' && post.last_error && (
          <p className="mt-2 rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700">失敗原因：{post.last_error}</p>
        )}
        {m.isError && <p className="mt-2 text-sm text-red-600">{errorText(m.error)}</p>}

        <div className="mt-4 flex flex-wrap items-center gap-2">
          {post.status === 'draft' && (
            <>
              <button type="button" disabled={m.isPending || !when} className={primary} onClick={() => m.mutate('schedule')}>
                排程提醒
              </button>
              <button type="button" disabled={m.isPending || content === post.content} className={secondary} onClick={() => m.mutate('save')}>
                儲存
              </button>
              <button
                type="button"
                disabled={m.isPending}
                className={`${btn} text-red-600 hover:bg-red-50`}
                onClick={() => confirmDelete() && m.mutate('delete')}
              >
                刪除
              </button>
            </>
          )}
          {post.status === 'scheduled' && (
            <>
              <button type="button" disabled={m.isPending || !when} className={primary} onClick={() => m.mutate('update')}>
                更新
              </button>
              <button type="button" disabled={m.isPending} className={secondary} onClick={() => m.mutate('unschedule')}>
                取消排程
              </button>
            </>
          )}
          {post.status === 'failed' && (
            <button type="button" disabled={m.isPending} className={primary} onClick={() => m.mutate('retry')}>
              重試
            </button>
          )}
          {post.status === 'notified' && (
            <button type="button" disabled={m.isPending} className={primary} onClick={() => m.mutate('posted')}>
              我已發出
            </button>
          )}
          <span className="ml-auto">
            <LinkedInButton content={content} />
          </span>
        </div>
      </div>
    </div>
  )
}

function inOneHour(): Date {
  return new Date(Date.now() + 60 * 60 * 1000)
}

function confirmDelete(): boolean {
  return window.confirm('確定要刪除這篇草稿？')
}
