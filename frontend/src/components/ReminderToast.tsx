import type { Post } from '../lib/types'
import LinkedInButton from './LinkedInButton'

interface Props {
  posts: Post[]
  onMarkPosted: (id: string) => void
  onDismiss: (id: string) => void
}

export default function ReminderToast({ posts, onMarkPosted, onDismiss }: Props) {
  if (posts.length === 0) return null
  return (
    <div className="fixed bottom-4 right-4 z-50 flex w-[22rem] max-w-[calc(100vw-2rem)] flex-col gap-2" aria-live="polite">
      {posts.map((p) => (
        <div key={p.id} className="rounded-2xl border border-amber-200 bg-white p-4 shadow-lg">
          <div className="flex items-start justify-between gap-2">
            <p className="text-sm font-semibold text-slate-900">
              🔔 該發文了：{p.content.split('\n').find((l) => l.trim()) ?? ''}
            </p>
            <button type="button" aria-label="關閉" onClick={() => onDismiss(p.id)} className="text-slate-400 hover:text-slate-700">
              ×
            </button>
          </div>
          <div className="mt-3 flex gap-2">
            <LinkedInButton content={p.content} small />
            <button
              type="button"
              onClick={() => onMarkPosted(p.id)}
              className="rounded-full bg-slate-800 px-3 py-1 text-xs font-medium text-white hover:bg-slate-700"
            >
              我已發出
            </button>
          </div>
        </div>
      ))}
    </div>
  )
}
