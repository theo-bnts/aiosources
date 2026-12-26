export const stremioMediaTypes = [
  { value: 'movie', label: 'Movies', group: 'Videos' },
  { value: 'series', label: 'Series', group: 'Videos' },
  { value: 'anime', label: 'Anime', group: 'Videos' },
]

export const catalogMediaTypes = [
  { value: 'movie', label: 'Movies', group: 'Videos' },
  { value: 'tv', label: 'Series', group: 'Videos' },
  { value: 'game', label: 'Games', group: 'Games' },
  { value: 'software', label: 'Software', group: 'Software' },
  { value: 'music', label: 'Music', group: 'Music' },
  { value: 'ebook', label: 'Ebooks', group: 'Books' },
  { value: 'audiobook', label: 'Audiobooks', group: 'Books' },
  { value: 'book', label: 'Other books', group: 'Books' },
]

export const torznabMediaTypes = [
  ...catalogMediaTypes,
  { value: 'other', label: 'Other / not identified' },
]

// A torrent keeps the type found during identification, even without a title.
export const torrentMediaTypes = [...catalogMediaTypes, { value: 'other', label: 'Unknown type' }]

// Review chooses a metadata work, independently of any release's book format.
export const reviewMediaTypes = [
  { value: 'movie', label: 'Movies', group: 'Videos' },
  { value: 'tv', label: 'Series', group: 'Videos' },
  { value: 'game', label: 'Games', group: 'Games' },
  { value: 'software', label: 'Software', group: 'Software' },
  { value: 'music', label: 'Music', group: 'Music' },
  { value: 'book', label: 'Books', group: 'Books' },
]

export function parseHttpEndpoint(value: string, base = window.location.origin): URL | null {
  if (!value) return null
  try {
    const parsed = new URL(value, base)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' ? parsed : null
  } catch {
    return null
  }
}

export function buildStremioInstallURL(manifest: string): string {
  if (!/^https?:\/\//.test(manifest)) return ''
  try {
    const parsed = new URL(manifest)
    if (
      (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') ||
      parsed.username ||
      parsed.password
    ) {
      return ''
    }
    return `stremio://${parsed.host}${parsed.pathname}${parsed.search}`
  } catch {
    return ''
  }
}
