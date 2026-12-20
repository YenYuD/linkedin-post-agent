import { PRESET_TOPICS } from '../config/presets'

export default function PresetTopics({ onPick, disabled }: { onPick: (t: string) => void; disabled: boolean }) {
  return (
    <div className="mx-auto max-w-lg py-10 text-center">
      <h2 className="text-lg font-semibold text-slate-800">最近學到什麼技術？</h2>
      <p className="mt-1 text-sm text-slate-500">說說看，我幫你寫成 LinkedIn 貼文。或從下面挑一個開始：</p>
      <div className="mt-6 grid gap-2">
        {PRESET_TOPICS.map((t) => (
          <button
            key={t}
            type="button"
            disabled={disabled}
            onClick={() => onPick(t)}
            className="rounded-xl border border-slate-200 bg-white px-4 py-3 text-left text-sm text-slate-700 hover:border-[#0a66c2] hover:text-[#0a66c2] disabled:opacity-50 transition"
          >
            {t.replace('幫我寫一篇：', '')}
          </button>
        ))}
      </div>
    </div>
  )
}
