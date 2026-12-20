import { useState } from 'react'
import { STATUS_LABEL, STATUS_STYLE } from '../lib/status'
import type { Post } from '../lib/types'

export default function DraftBlock({ post, onOpen }: { post: Post; onOpen: () => void }) {
  const [imgFailed, setImgFailed] = useState(false)
  return (
    <div className="flex justify-start">
      <div className="w-full max-w-[85%]">
        <button
          type="button"
          onClick={onOpen}
          className="block w-full rounded-2xl rounded-bl-sm border border-slate-200 bg-white px-4 py-3 text-left transition hover:border-[#0a66c2]"
        >
          <span className="flex items-center gap-2 text-xs text-slate-500">
            <span className={`rounded-full px-2 py-0.5 font-medium ${STATUS_STYLE[post.status]}`}>{STATUS_LABEL[post.status]}</span>
            點一下可以編輯
          </span>
          <span className="mt-2 block text-sm leading-relaxed text-slate-800 whitespace-pre-wrap">{post.content}</span>
        </button>
        {post.card && !imgFailed && (
          <button type="button" onClick={onOpen} className="mt-2 block" aria-label="開啟配圖">
            <img
              key={post.updated_at}
              src={`/api/posts/${encodeURIComponent(post.id)}/card?v=${encodeURIComponent(post.updated_at)}`}
              alt="配圖"
              onError={() => setImgFailed(true)}
              className="aspect-square w-72 max-w-full rounded-xl border border-slate-200 bg-slate-100 object-cover transition hover:border-[#0a66c2]"
            />
          </button>
        )}
      </div>
    </div>
  )
}
