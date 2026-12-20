import type { ConversationView, Me, Post } from './types'

export class ApiError extends Error {
  code: string
  status: number
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'network', '連不上伺服器，請檢查網路')
  }
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new ApiError(res.status, data?.error?.code ?? 'internal', data?.error?.message ?? '系統錯誤，請稍後再試')
  }
  return data as T
}

type PostResp = { post: Post }

export const me = () => call<Me>('GET', '/api/me')
export const loginOwner = (password: string) => call<{ role: string }>('POST', '/api/auth/login', { password })
export const loginGuest = () => call<{ role: string }>('POST', '/api/auth/guest')
export const logout = () => call<{ ok: boolean }>('POST', '/api/auth/logout')

export const createConversation = () => call<ConversationView>('POST', '/api/conversations')
export const latestConversation = () => call<ConversationView>('GET', '/api/conversations/latest')
export const getConversation = (id: string) => call<ConversationView>('GET', `/api/conversations/${id}`)
export const sendMessage = (id: string, text: string) =>
  call<ConversationView>('POST', `/api/conversations/${id}/messages`, { text })
export const approve = (actionId: string) => call<ConversationView>('POST', `/api/actions/${actionId}/approve`)
export const reject = (actionId: string, reason: string) =>
  call<ConversationView>('POST', `/api/actions/${actionId}/reject`, { reason })

export const listPosts = () => call<{ posts: Post[] }>('GET', '/api/posts').then((r) => r.posts)
export const updatePost = (id: string, patch: { content?: string; publish_at?: string }) =>
  call<PostResp>('PATCH', `/api/posts/${id}`, patch).then((r) => r.post)
export const schedulePost = (id: string, publishAt: string) =>
  call<PostResp>('POST', `/api/posts/${id}/schedule`, { publish_at: publishAt }).then((r) => r.post)
export const unschedulePost = (id: string) => call<PostResp>('POST', `/api/posts/${id}/unschedule`).then((r) => r.post)
export const retryPost = (id: string) => call<PostResp>('POST', `/api/posts/${id}/retry`).then((r) => r.post)
export const markPosted = (id: string) => call<PostResp>('POST', `/api/posts/${id}/mark-posted`).then((r) => r.post)
export const deletePost = (id: string) => call<{ ok: boolean }>('DELETE', `/api/posts/${id}`)
