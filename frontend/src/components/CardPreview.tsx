import { useState } from 'react'

export default function CardPreview({ postId, version }: { postId: string; version: string }) {
  const [state, setState] = useState<'loading' | 'ready' | 'error'>('loading')
  const src = `/api/posts/${encodeURIComponent(postId)}/card?v=${encodeURIComponent(version)}`

  return (
    <div className="mt-3">
      <div className="relative aspect-square w-full max-w-xs overflow-hidden rounded-lg border border-slate-200 bg-slate-100">
        {state !== 'error' && (
          <img
            src={src}
            alt="配圖預覽"
            className={`h-full w-full object-cover transition-opacity ${state === 'ready' ? 'opacity-100' : 'opacity-0'}`}
            onLoad={() => setState('ready')}
            onError={() => setState('error')}
          />
        )}
        {state === 'loading' && <p className="absolute inset-0 flex items-center justify-center text-sm text-slate-500">配圖產生中…</p>}
        {state === 'error' && (
          <p className="absolute inset-0 flex items-center justify-center p-4 text-center text-sm text-slate-500">配圖暫時產生不出來</p>
        )}
      </div>
      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1">
        <a
          href={`${src}&download=1`}
          download="linkedin-card.png"
          className="rounded-full border border-slate-300 px-4 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50"
        >
          下載配圖
        </a>
        <span className="text-xs text-slate-500">LinkedIn 發文時記得自己把圖片加進去</span>
      </div>
    </div>
  )
}
