import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import Chat from '../components/Chat'
import PostEditor from '../components/PostEditor'
import PostsPanel from '../components/PostsPanel'
import ReminderToast from '../components/ReminderToast'
import * as api from '../lib/api'
import { ApiError } from '../lib/api'
import { errorText } from '../lib/errors'
import type { ConversationView, Post } from '../lib/types'

const CONV_KEY = 'conversationId'

async function loadConversation(): Promise<ConversationView> {
  const saved = localStorage.getItem(CONV_KEY)
  if (saved) {
    try {
      return await api.getConversation(saved)
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 404)) throw e
    }
  }
  try {
    const v = await api.latestConversation()
    localStorage.setItem(CONV_KEY, v.id)
    return v
  } catch (e) {
    if (!(e instanceof ApiError && e.status === 404)) throw e
  }
  const v = await api.createConversation()
  localStorage.setItem(CONV_KEY, v.id)
  return v
}

export default function MainPage() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [tab, setTab] = useState<'chat' | 'posts'>('chat')
  const [pendingText, setPendingText] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [highlight, setHighlight] = useState<string | null>(null)
  const [editing, setEditing] = useState<Post | null>(null)
  const [reminders, setReminders] = useState<Post[]>([])
  const prevStatus = useRef<Map<string, string> | null>(null)

  const meQ = useQuery({ queryKey: ['me'], queryFn: api.me })
  const authed = meQ.isSuccess
  const convQ = useQuery({ queryKey: ['conversation'], queryFn: loadConversation, enabled: authed })
  const postsQ = useQuery({ queryKey: ['posts'], queryFn: api.listPosts, enabled: authed, refetchInterval: 10_000 })

  useEffect(() => {
    if (meQ.error instanceof ApiError && meQ.error.status === 401) navigate('/login', { replace: true })
  }, [meQ.error, navigate])
  useEffect(() => {
    for (const q of [convQ, postsQ]) {
      if (q.error instanceof ApiError && q.error.status === 401) navigate('/login', { replace: true })
    }
  }, [convQ, postsQ, navigate])

  // Pop a reminder when a post newly becomes notified.
  useEffect(() => {
    const posts = postsQ.data
    if (!posts) return
    const prev = prevStatus.current
    if (prev) {
      const fresh = posts.filter((p) => p.status === 'notified' && prev.has(p.id) && prev.get(p.id) !== 'notified')
      if (fresh.length) setReminders((r) => [...r.filter((x) => !fresh.some((f) => f.id === x.id)), ...fresh])
    }
    prevStatus.current = new Map(posts.map((p) => [p.id, p.status]))
    setReminders((r) => r.filter((x) => posts.some((p) => p.id === x.id && p.status === 'notified')))
  }, [postsQ.data])

  const afterTurn = (v: ConversationView) => {
    qc.setQueryData(['conversation'], v)
    qc.invalidateQueries({ queryKey: ['posts'] })
    qc.invalidateQueries({ queryKey: ['me'] })
  }
  const onTurnError = (e: unknown) => {
    setError(errorText(e))
    if (e instanceof ApiError && e.status === 401) navigate('/login', { replace: true })
    qc.invalidateQueries({ queryKey: ['conversation'] })
    qc.invalidateQueries({ queryKey: ['me'] })
  }

  const send = useMutation({
    mutationFn: (text: string) => api.sendMessage(convQ.data!.id, text),
    onMutate: (text) => {
      setError(null)
      setPendingText(text)
    },
    onSuccess: afterTurn,
    onError: onTurnError,
    onSettled: () => setPendingText(null),
  })
  const decide = useMutation({
    mutationFn: ({ id, ok, reason }: { id: string; ok: boolean; reason?: string }) => (ok ? api.approve(id) : api.reject(id, reason ?? '')),
    onMutate: () => setError(null),
    onSuccess: afterTurn,
    onError: onTurnError,
  })
  const newConv = useMutation({
    mutationFn: api.createConversation,
    onSuccess: (v) => {
      localStorage.setItem(CONV_KEY, v.id)
      setError(null)
      qc.setQueryData(['conversation'], v)
    },
    onError: onTurnError,
  })
  const posted = useMutation({
    mutationFn: api.markPosted,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['posts'] }),
  })
  const logout = useMutation({
    mutationFn: api.logout,
    onSettled: () => {
      localStorage.removeItem(CONV_KEY)
      qc.clear()
      navigate('/login', { replace: true })
    },
  })

  if (!authed) {
    return <div className="flex h-full items-center justify-center text-slate-400">{meQ.isError && !(meQ.error instanceof ApiError && meQ.error.status === 401) ? errorText(meQ.error) : '載入中…'}</div>
  }
  const me = meQ.data
  const busy = send.isPending || decide.isPending

  const focusPost = (id: string) => {
    setHighlight(id)
    setTab('posts')
  }

  return (
    <div className="flex h-full flex-col bg-slate-50">
      <header className="flex items-center gap-3 border-b border-slate-200 bg-white px-4 py-2.5">
        <span className="inline-flex h-7 w-7 items-center justify-center rounded-md bg-[#0a66c2] text-sm font-bold text-white">in</span>
        <h1 className="font-semibold text-slate-900">LinkedIn 發文助理</h1>
        <span className="hidden sm:inline rounded-full bg-slate-100 px-2.5 py-0.5 text-xs text-slate-600">
          {me.role === 'owner' ? '擁有者・提醒會寄到信箱' : `訪客・今天剩 ${me.remaining_today} 次`}
        </span>
        <div className="ml-auto flex items-center gap-2">
          <button
            type="button"
            disabled={busy || newConv.isPending}
            onClick={() => newConv.mutate()}
            className="rounded-full border border-slate-300 px-3 py-1 text-sm text-slate-700 hover:bg-slate-50 disabled:opacity-50"
          >
            新對話
          </button>
          <button type="button" onClick={() => logout.mutate()} className="px-2 py-1 text-sm text-slate-500 hover:text-slate-800">
            登出
          </button>
        </div>
      </header>

      <div className="flex border-b border-slate-200 bg-white lg:hidden" role="tablist">
        {(['chat', 'posts'] as const).map((t) => (
          <button
            key={t}
            role="tab"
            aria-selected={tab === t}
            onClick={() => setTab(t)}
            className={`flex-1 py-2 text-sm ${tab === t ? 'border-b-2 border-[#0a66c2] font-semibold text-[#0a66c2]' : 'text-slate-500'}`}
          >
            {t === 'chat' ? '聊天' : `貼文${postsQ.data?.length ? `（${postsQ.data.length}）` : ''}`}
          </button>
        ))}
      </div>

      <div className="flex flex-1 min-h-0">
        <div className={`${tab === 'chat' ? 'flex' : 'hidden'} lg:flex flex-1 min-w-0 flex-col`}>
          <Chat
            view={convQ.data}
            pendingText={pendingText}
            busy={busy}
            error={error ?? (convQ.isError ? errorText(convQ.error) : null)}
            onSend={(t) => send.mutate(t)}
            onApprove={(id) => decide.mutate({ id, ok: true })}
            onReject={(id, reason) => decide.mutate({ id, ok: false, reason })}
            onFocusPost={focusPost}
            posts={postsQ.data}
            onOpenPost={setEditing}
          />
        </div>
        <aside className={`${tab === 'posts' ? 'block' : 'hidden'} lg:block w-full lg:w-[26rem] shrink-0 border-l border-slate-200 bg-slate-50`}>
          <PostsPanel posts={postsQ.data} loading={postsQ.isLoading} highlightId={highlight} onOpen={setEditing} />
        </aside>
      </div>

      {editing && <PostEditor key={editing.id} post={postsQ.data?.find((p) => p.id === editing.id) ?? editing} onClose={() => setEditing(null)} />}
      <ReminderToast
        posts={reminders}
        onMarkPosted={(id) => {
          posted.mutate(id)
          setReminders((r) => r.filter((x) => x.id !== id))
        }}
        onDismiss={(id) => setReminders((r) => r.filter((x) => x.id !== id))}
      />
    </div>
  )
}
