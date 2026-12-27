/**
 * Triggers a client-side file download from an in-memory Blob using a
 * sanitized filename and revokes the temporary object URL after click dispatch.
 */
export function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.rel = 'noopener noreferrer'
  // Control characters are matched on purpose, to keep them out of the file name.
  // oxlint-disable-next-line no-control-regex
  link.download = filename.replace(/[\u0000-\u001f\u007f/\\]+/g, '_').trim() || 'download'
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}

// A same-origin attachment frame starts the browser download without replacing
// the application or opening a tab. Provider responses cannot execute scripts.
// An attachment never loads in the frame, so a loaded page is a refused download.
export function prepareBrowserDownload() {
  let active = true
  return {
    cancel() {
      active = false
    },
    start(url: string, onRefused: () => void) {
      if (!active) return false
      try {
        const destination = new URL(url, window.location.origin)
        if (
          destination.origin !== window.location.origin ||
          destination.username ||
          destination.password ||
          ![
            '/api/catalog-downloads/',
            '/api/public/catalog-downloads/',
            '/api/settings/storage/database/export/',
          ].some((prefix) => destination.pathname.startsWith(prefix)) ||
          destination.search ||
          destination.hash
        )
          return false
        const frame = document.createElement('iframe')
        frame.hidden = true
        frame.title = 'File download'
        frame.dataset.catalogDownload = ''
        frame.sandbox.add('allow-downloads')
        frame.referrerPolicy = 'no-referrer'
        frame.src = destination.href
        // Attachment delivery belongs to the browser once its response arrives.
        // Leave enough time for connection setup, independently of page routing.
        const remove = () => {
          window.clearTimeout(timer)
          if (typeof window.removeEventListener === 'function') {
            window.removeEventListener('session-expired', remove)
          }
          frame.remove()
        }
        const timer = window.setTimeout(remove, 120_000)
        frame.addEventListener('load', () => {
          remove()
          onRefused()
        })
        if (typeof window.addEventListener === 'function') {
          window.addEventListener('session-expired', remove, { once: true })
        }
        document.body.append(frame)
        active = false
        return true
      } catch {
        return false
      }
    },
  }
}
