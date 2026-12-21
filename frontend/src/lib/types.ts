export type PostStatus = 'draft' | 'scheduled' | 'notifying' | 'notified' | 'posted' | 'failed'

export interface Post {
  id: string
  content: string
  language: 'zh' | 'en'
  status: PostStatus
  publish_at: string | null
  attempts: number
  last_error: string
  notified_at: string | null
  posted_at: string | null
  created_at: string
  updated_at: string
  share_url: string
  card: PostCard | null
}

export interface PostCard {
  title: string
  points: string[]
  code: string
  tag: string
  lang?: string
}

export interface Me {
  role: 'owner' | 'guest'
  remaining_today: number
}

export interface ActionView {
  id: string
  tool: 'schedule_post' | 'unschedule_post'
  status: 'pending' | 'approved' | 'rejected'
  reject_reason?: string
  post_content: string
  publish_at?: string
}

export interface Item {
  kind: 'user' | 'assistant' | 'tool' | 'approval'
  text?: string
  tool?: string
  post_id?: string
  action?: ActionView
}

export interface ConversationView {
  id: string
  status: 'idle' | 'running' | 'awaiting_approval'
  items: Item[]
  notice?: string
}
