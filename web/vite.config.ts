import { fileURLToPath, URL } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const apiTarget = process.env.API_PROXY_TARGET || 'http://127.0.0.1:8080'

const PHOSPHOR_DEF_RE = /@phosphor-icons[\\/]react[\\/]dist[\\/]defs[\\/]([^\\/]+)\.es\.js$/
// Only regular weight is rendered globally (via IconContext), plus fill on
// BellIcon and WarningCircleIcon in catalog poster rails. Stripping unused
// weights removes ~80% of icon SVG path data from the bundle.
const PHOSPHOR_EXTRA_WEIGHTS: Record<string, readonly string[]> = {
  Bell: ['fill'],
  WarningCircle: ['fill'],
}

function trimPhosphorWeights(code: string, keep: ReadonlySet<string>): string | null {
  const marker = 'new Map(['
  const start = code.indexOf(marker)
  if (start === -1) return null
  const arrayStart = start + marker.length - 1
  const arrayEnd = code.indexOf(']);', arrayStart)
  if (arrayEnd === -1) return null

  const entries: string[] = []
  let i = arrayStart + 1
  while (i < arrayEnd) {
    while (i < arrayEnd && /[\s,]/.test(code[i]!)) i++
    if (i >= arrayEnd || code[i] !== '[') break
    const entryStart = i
    let depth = 0
    let inString: string | null = null
    let escaped = false
    for (; i < arrayEnd; i++) {
      const ch = code[i]!
      if (inString) {
        if (escaped) escaped = false
        else if (ch === '\\') escaped = true
        else if (ch === inString) inString = null
        continue
      }
      if (ch === '"' || ch === "'" || ch === '`') {
        inString = ch
      } else if (ch === '[') {
        depth++
      } else if (ch === ']') {
        depth--
        if (depth === 0) {
          i++
          break
        }
      }
    }
    const entry = code.slice(entryStart, i)
    const weightMatch = /^\[\s*"([a-z]+)"\s*,/.exec(entry)
    if (!weightMatch || keep.has(weightMatch[1]!)) {
      entries.push(entry)
    }
  }
  if (entries.length === 0) return null
  return `${code.slice(0, arrayStart + 1)}\n${entries.join(',\n')}\n${code.slice(arrayEnd)}`
}

function phosphorWeightTrimPlugin(): Plugin {
  return {
    name: 'aiosources-phosphor-weight-trim',
    enforce: 'pre',
    transform(code, id) {
      const match = PHOSPHOR_DEF_RE.exec(id)
      if (!match) return null
      const iconName = match[1]!
      const keep = new Set<string>(['regular', ...(PHOSPHOR_EXTRA_WEIGHTS[iconName] ?? [])])
      const trimmed = trimPhosphorWeights(code, keep)
      return trimmed ? { code: trimmed, map: null } : null
    },
  }
}

function preloadPrimaryFontPlugin(): Plugin {
  return {
    name: 'aiosources-preload-primary-font',
    transformIndexHtml: {
      order: 'post',
      handler(html, ctx) {
        if (!ctx.bundle) return html
        const primaryFont = Object.keys(ctx.bundle).find((file) =>
          /^assets\/geist-latin-wght-normal-[^/]+\.woff2$/.test(file),
        )
        if (!primaryFont) return html
        const tag = `<link rel="preload" as="font" type="font/woff2" href="/${primaryFont}" crossorigin>`
        return html.replace('</head>', `    ${tag}\n  </head>`)
      },
    },
  }
}

export default defineConfig({
  plugins: [phosphorWeightTrimPlugin(), react(), tailwindcss(), preloadPrimaryFontPlugin()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    host: '127.0.0.1',
    proxy: {
      '/api': { target: apiTarget, changeOrigin: false },
      '/healthz': { target: apiTarget, changeOrigin: false },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    rolldownOptions: {
      output: {
        codeSplitting: {
          minSize: 15_000,
          groups: [
            {
              name: 'vendor-react',
              test: /[\\/]node_modules[\\/](react|react-dom|scheduler|react-router|react-router-dom)[\\/]/,
              priority: 40,
            },
            {
              name: 'vendor-query',
              test: /[\\/]node_modules[\\/]@tanstack[\\/]/,
              priority: 35,
            },
            {
              name: 'vendor-radix',
              test: /[\\/]node_modules[\\/](radix-ui|@radix-ui|@floating-ui)[\\/]/,
              priority: 30,
            },
            {
              name: 'vendor-codemirror',
              test: /[\\/]node_modules[\\/](@codemirror|@lezer|@uiw|style-mod|w3c-keyname|crelt)[\\/]/,
              priority: 25,
            },
            {
              name: 'vendor-icons',
              test: /[\\/]node_modules[\\/]@phosphor-icons[\\/]/,
              priority: 20,
            },
            {
              // Consolidate tiny shared UI primitives and lib helpers (0.2-5 KB
              // micro-chunks) into one cacheable chunk so HTTP/1.1 navigations
              // do not fan out across 25+ micro-requests.
              name: 'app-shared',
              test: (id: string) =>
                /[\\/]src[\\/](components[\\/]ui|(?:features[\\/][^\\/]+[\\/])?lib|app[\\/]navigation)[\\/]/.test(
                  id,
                ) && !/[\\/](code-editor|settings-catalog)/.test(id),
              minShareCount: 2,
              priority: 10,
            },
          ],
        },
      },
    },
  },
})
