// Same format as the backend's notify.ShareURL.
export function shareUrl(content: string): string {
  return 'https://www.linkedin.com/feed/?shareActive=true&text=' + encodeURIComponent(content)
}
