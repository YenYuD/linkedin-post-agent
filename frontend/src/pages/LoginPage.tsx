import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { ApiError, loginGuest, loginOwner } from '../lib/api'

function loginError(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === 'bad_password') return '密碼錯誤'
    if (err.code === 'too_many_attempts') return '嘗試太多次，請一分鐘後再試'
    return err.message
  }
  return '登入失敗，請再試一次'
}

export default function LoginPage() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [password, setPassword] = useState('')
  const [ownerOpen, setOwnerOpen] = useState(false)

  const done = () => {
    qc.clear()
    navigate('/', { replace: true })
  }
  const guest = useMutation({ mutationFn: loginGuest, onSuccess: done })
  const owner = useMutation({ mutationFn: () => loginOwner(password), onSuccess: done })

  return (
    <main className="min-h-full bg-slate-50 flex items-center justify-center px-4 py-12">
      <div className="w-full max-w-md">
        <div className="flex items-center gap-2 mb-6">
          <span className="inline-flex h-9 w-9 items-center justify-center rounded-lg bg-[#0a66c2] text-white font-bold">in</span>
          <h1 className="text-2xl font-semibold text-slate-900">LinkedIn 發文助理</h1>
        </div>
        <p className="text-slate-600 leading-relaxed mb-8">
          跟 AI 聊你學到的技術，它幫你寫成貼文，並在你想發的時間提醒你。
        </p>

        <button
          type="button"
          onClick={() => guest.mutate()}
          disabled={guest.isPending}
          className="w-full rounded-full bg-[#0a66c2] px-5 py-3 text-white font-semibold shadow-sm hover:bg-[#004182] disabled:opacity-60 transition"
        >
          {guest.isPending ? '準備中…' : '以訪客試用'}
        </button>
        {guest.isError && <p className="mt-2 text-sm text-red-600">{loginError(guest.error)}</p>}
        <p className="mt-3 text-sm text-slate-500">
          訪客的提醒是 app 內通知，不會寄信，也不會發到 LinkedIn。訪客資料 24 小時後自動刪除。
        </p>

        <div className="mt-10 border-t border-slate-200 pt-6">
          <button
            type="button"
            onClick={() => setOwnerOpen((v) => !v)}
            className="text-sm text-slate-600 hover:text-slate-900"
            aria-expanded={ownerOpen}
          >
            {ownerOpen ? '▾' : '▸'} 擁有者登入
          </button>
          {ownerOpen && (
            <form
              className="mt-4 flex gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                if (password) owner.mutate()
              }}
            >
              <input
                type="password"
                autoComplete="current-password"
                aria-label="密碼"
                placeholder="密碼"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="flex-1 rounded-lg border border-slate-300 px-3 py-2 focus:outline-none focus:ring-2 focus:ring-[#0a66c2]"
              />
              <button
                type="submit"
                disabled={owner.isPending || !password}
                className="rounded-lg bg-slate-800 px-4 py-2 text-white disabled:opacity-50"
              >
                登入
              </button>
            </form>
          )}
          {owner.isError && <p className="mt-2 text-sm text-red-600">{loginError(owner.error)}</p>}
        </div>
      </div>
    </main>
  )
}
