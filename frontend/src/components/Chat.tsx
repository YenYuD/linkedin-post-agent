import { useEffect, useRef, useState } from 'react'
import type { ConversationView, Item, Post } from '../lib/types'
import ApprovalCard from './ApprovalCard'
import DraftBlock from './DraftBlock'
import PresetTopics from './PresetTopics'

interface Props {
  view: ConversationView | undefined
  pendingText: string | null
  busy: boolean
  error: string | null
  onSend: (text: string) => void
  onApprove: (actionId: string) => void
  onReject: (actionId: string, reason: string) => void
  onFocusPost: (postId: string) => void
  posts: Post[] | undefined
  onOpenPost: (post: Post) => void
}

const DRAFT_TOOLS = new Set(['create_draft', 'update_draft'])

export default function Chat({ view, pendingText, busy, error, onSend, onApprove, onReject, onFocusPost, posts, onOpenPost }: Props) {
  const [text, setText] = useState('')
  const bottom = useRef<HTMLDivElement>(null)
  const items: Item[] = view?.items ?? []
  const awaiting = view?.status === 'awaiting_approval'
  // Only the latest create/update of each post shows the full draft; earlier ones stay one line.
  const latestDraftItem = new Map<string, number>()
  items.forEach((it, i) => {
    if (it.kind === 'tool' && it.post_id && it.tool && DRAFT_TOOLS.has(it.tool)) latestDraftItem.set(it.post_id, i)
  })

  useEffect(() => {
    bottom.current?.scrollIntoView({ behavior: 'smooth', block: 'end' })
  }, [items.length, pendingText, busy, error, view?.notice, posts?.length])

  const submit = () => {
    const t = text.trim()
    if (!t || busy) return
    onSend(t)
    setText('')
  }

  return (
    <section className="flex h-full min-h-0 flex-col">
      <div className="flex-1 min-h-0 overflow-y-auto px-4 py-4 space-y-3">
        {items.length === 0 && !pendingText ? (
          <PresetTopics onPick={onSend} disabled={busy || !view} />
        ) : (
          items.map((it, i) => {
            const post = it.post_id && latestDraftItem.get(it.post_id) === i ? posts?.find((p) => p.id === it.post_id) : undefined
            return post ? (
              <DraftBlock key={`${i}-${post.updated_at}`} post={post} onOpen={() => onOpenPost(post)} />
            ) : (
              <ChatItem key={i} item={it} busy={busy} onApprove={onApprove} onReject={onReject} onFocusPost={onFocusPost} />
            )
          })
        )}
        {pendingText && (
          <div className="flex justify-end">
            <div className="max-w-[80%] rounded-2xl rounded-br-sm bg-[#0a66c2] px-4 py-2 text-white whitespace-pre-wrap opacity-80">{pendingText}</div>
          </div>
        )}
        {busy && <p className="text-sm text-slate-400 animate-pulse">思考中…</p>}
        {view?.notice && <p className="rounded-lg bg-amber-50 px-3 py-2 text-sm text-amber-800">{view.notice}</p>}
        {error && <p className="rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700">{error}</p>}
        <div ref={bottom} />
      </div>

      <form
        className="border-t border-slate-200 bg-white p-3"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <div className="flex items-end gap-2">
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                submit()
              }
            }}
            rows={2}
            disabled={busy || awaiting || !view}
            placeholder={awaiting ? '請先處理上面的確認卡' : '說說你學到的技術，或要怎麼改…（Enter 送出，Shift+Enter 換行）'}
            aria-label="訊息"
            className="flex-1 resize-none rounded-xl border border-slate-300 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-[#0a66c2] disabled:bg-slate-50"
          />
          <button
            type="submit"
            disabled={busy || awaiting || !text.trim() || !view}
            className="rounded-full bg-[#0a66c2] px-5 py-2 text-sm font-semibold text-white hover:bg-[#004182] disabled:opacity-40"
          >
            送出
          </button>
        </div>
      </form>
    </section>
  )
}

function ChatItem({
  item,
  busy,
  onApprove,
  onReject,
  onFocusPost,
}: {
  item: Item
  busy: boolean
  onApprove: (id: string) => void
  onReject: (id: string, reason: string) => void
  onFocusPost: (id: string) => void
}) {
  switch (item.kind) {
    case 'user':
      return (
        <div className="flex justify-end">
          <div className="max-w-[80%] rounded-2xl rounded-br-sm bg-[#0a66c2] px-4 py-2 text-white whitespace-pre-wrap">{item.text}</div>
        </div>
      )
    case 'assistant':
      return (
        <div className="flex justify-start">
          <div className="max-w-[85%] rounded-2xl rounded-bl-sm bg-white border border-slate-200 px-4 py-2 text-slate-800 whitespace-pre-wrap">
            {item.text}
          </div>
        </div>
      )
    case 'tool':
      return item.post_id ? (
        <button type="button" onClick={() => onFocusPost(item.post_id!)} className="block text-xs text-slate-500 hover:text-[#0a66c2]">
          ⚙ {item.text} →
        </button>
      ) : (
        <p className="text-xs text-slate-400">⚙ {item.text}</p>
      )
    case 'approval':
      return item.action ? (
        <ApprovalCard
          action={item.action}
          busy={busy}
          onApprove={() => onApprove(item.action!.id)}
          onReject={(reason) => onReject(item.action!.id, reason)}
        />
      ) : null
  }
}
