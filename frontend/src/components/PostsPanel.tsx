import { useEffect, useRef, useState } from 'react'
import { STATUS_LABEL, STATUS_ORDER, STATUS_STYLE } from '../lib/status'
import { formatTaipei } from '../lib/time'
import type { Post } from '../lib/types'
import LinkedInButton from './LinkedInButton'

interface Props {
  posts: Post[] | undefined
  loading: boolean
  highlightId: string | null
  onOpen: (p: Post) => void
}

export default function PostsPanel({ posts, loading, highlightId, onOpen }: Props) {
  const refs = useRef<Record<string, HTMLDivElement | null>>({})

  useEffect(() => {
    if (highlightId) refs.current[highlightId]?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }, [highlightId, posts])

  if (loading && !posts) return <p className="p-6 text-sm text-slate-400">載入中…</p>
  if (!posts || posts.length === 0) {
    return <p className="p-6 text-sm text-slate-500">還沒有貼文。在左邊跟助理聊聊，寫好的草稿會出現在這裡。</p>
  }

  return (
    <div className="h-full overflow-y-auto p-4 space-y-6">
      {STATUS_ORDER.map((status) => {
        const group = posts.filter((p) => p.status === status)
        if (group.length === 0) return null
        return (
          <section key={status}>
            <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-500">
              {STATUS_LABEL[status]}（{group.length}）
            </h3>
            <div className="space-y-2">
              {group.map((p) => (
                <div
                  key={p.id}
                  ref={(el) => {
                    refs.current[p.id] = el
                  }}
                  role="button"
                  tabIndex={0}
                  onClick={() => onOpen(p)}
                  onKeyDown={(e) => e.key === 'Enter' && onOpen(p)}
                  className={`cursor-pointer rounded-xl border bg-white p-3 transition hover:border-[#0a66c2] ${
                    highlightId === p.id ? 'border-[#0a66c2] ring-2 ring-[#0a66c2]/30' : 'border-slate-200'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${STATUS_STYLE[p.status]}`}>{STATUS_LABEL[p.status]}</span>
                    <span className="text-xs text-slate-500">
                      {p.publish_at ? formatTaipei(p.publish_at) : formatTaipei(p.updated_at)}
                    </span>
                  </div>
                  <div className="mt-2 flex items-start gap-3">
                    <p className="min-w-0 flex-1 text-sm text-slate-700 line-clamp-3 whitespace-pre-line">{p.content}</p>
                    {p.card && <CardThumb key={p.updated_at} postId={p.id} version={p.updated_at} />}
                  </div>
                  {p.status === 'failed' && p.last_error && <p className="mt-1 text-xs text-red-600 line-clamp-1">{p.last_error}</p>}
                  <div className="mt-2">
                    <LinkedInButton content={p.content} small />
                  </div>
                </div>
              ))}
            </div>
          </section>
        )
      })}
    </div>
  )
}

function CardThumb({ postId, version }: { postId: string; version: string }) {
  const [failed, setFailed] = useState(false)
  if (failed) return null
  return (
    <img
      src={`/api/posts/${encodeURIComponent(postId)}/card?v=${encodeURIComponent(version)}`}
      alt="配圖"
      loading="lazy"
      onError={() => setFailed(true)}
      className="h-20 w-20 flex-none rounded-md border border-slate-200 bg-slate-100 object-cover"
    />
  )
}
