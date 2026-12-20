import { shareUrl } from '../lib/linkedin'

export default function LinkedInButton({ content, small }: { content: string; small?: boolean }) {
  return (
    <a
      href={shareUrl(content)}
      target="_blank"
      rel="noopener noreferrer"
      onClick={(e) => e.stopPropagation()}
      className={`inline-flex items-center gap-1 rounded-full border border-[#0a66c2] text-[#0a66c2] font-medium hover:bg-blue-50 transition ${
        small ? 'px-3 py-1 text-xs' : 'px-4 py-1.5 text-sm'
      }`}
    >
      在 LinkedIn 開啟 ↗
    </a>
  )
}
