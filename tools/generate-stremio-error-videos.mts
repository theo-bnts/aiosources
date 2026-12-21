#!/usr/bin/env node
// Generates branded Mist UI Stremio playback error videos from tools/stremio-error-videos.json.
// Usage: node tools/generate-stremio-error-videos.mts [--only <slug>] [--preview <dir>]

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import { createRequire } from 'node:module'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import type * as PlaywrightCore from 'playwright-core'

type ToneKey = 'danger' | 'warning' | 'info'

interface ToneStyle {
  accent: string
  glowRgb: string
  badgeBg: string
  badgeBorder: string
  icon: string
}

interface ErrorVideoSpec {
  slug: string
  tone: ToneKey
  badge: string
  headline: [string, string]
  subtitle: string
  steps: string[]
}

interface RenderAssets {
  geistSans: string
  geistMono: string
  logoSvg: string
}

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, '..')
const manifestPath = path.join(__dirname, 'stremio-error-videos.json')
const outputDir = path.join(repoRoot, 'internal', 'stremio', 'errorvideos')

const geistSansPath = path.join(
  repoRoot,
  'web',
  'node_modules',
  '@fontsource-variable',
  'geist',
  'files',
  'geist-latin-wght-normal.woff2',
)
const geistMonoPath = path.join(
  repoRoot,
  'web',
  'node_modules',
  '@fontsource-variable',
  'geist-mono',
  'files',
  'geist-mono-latin-wght-normal.woff2',
)
const logoSvgPath = path.join(repoRoot, 'web', 'public', 'favicon.svg')

const TONES: Record<ToneKey, ToneStyle> = {
  danger: {
    accent: '#f5a29b',
    glowRgb: '245 162 155',
    badgeBg: 'rgba(245, 162, 155, 0.13)',
    badgeBorder: 'rgba(245, 162, 155, 0.34)',
    icon: '<svg viewBox="0 0 256 256" fill="currentColor" aria-hidden="true"><path d="M128,24A104,104,0,1,0,232,128,104.11,104.11,0,0,0,128,24Zm-8,56a8,8,0,0,1,16,0v56a8,8,0,0,1-16,0Zm8,104a12,12,0,1,1,12-12A12,12,0,0,1,128,184Z"/></svg>',
  },
  warning: {
    accent: '#fcd34d',
    glowRgb: '252 211 77',
    badgeBg: 'rgba(252, 211, 77, 0.13)',
    badgeBorder: 'rgba(252, 211, 77, 0.34)',
    icon: '<svg viewBox="0 0 256 256" fill="currentColor" aria-hidden="true"><path d="M236.8,188.09,149.35,36.22h0a24.76,24.76,0,0,0-42.7,0L19.2,188.09a23.51,23.51,0,0,0,0,23.72A24.35,24.35,0,0,0,40.55,224h174.9a24.35,24.35,0,0,0,21.33-12.19A23.51,23.51,0,0,0,236.8,188.09ZM120,104a8,8,0,0,1,16,0v40a8,8,0,0,1-16,0Zm8,88a12,12,0,1,1,12-12A12,12,0,0,1,128,192Z"/></svg>',
  },
  info: {
    accent: '#7dd3fc',
    glowRgb: '125 211 252',
    badgeBg: 'rgba(125, 211, 252, 0.14)',
    badgeBorder: 'rgba(125, 211, 252, 0.35)',
    icon: '<svg viewBox="0 0 256 256" fill="currentColor" aria-hidden="true"><path d="M128,24A104,104,0,1,0,232,128,104.11,104.11,0,0,0,128,24Zm0,192a88,88,0,1,1,88-88A88.1,88.1,0,0,1,128,216Zm64-88a8,8,0,0,1-8,8H128a8,8,0,0,1-8-8V72a8,8,0,0,1,16,0v48h48A8,8,0,0,1,192,128Z"/></svg>',
  },
}

function parseArgs(argv: string[]): { only: string; previewDir: string } {
  let only = ''
  let previewDir = ''
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--only') {
      only = argv[++i] || ''
    } else if (arg === '--preview') {
      previewDir = argv[++i] || ''
    } else if (arg === '--help' || arg === '-h') {
      console.log(
        'Usage: node tools/generate-stremio-error-videos.mts [--only <slug>] [--preview <dir>]',
      )
      process.exit(0)
    } else {
      throw new Error(`Unknown argument: ${arg}`)
    }
  }
  return { only, previewDir }
}

function escapeHtml(text: string): string {
  return String(text)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
}

function renderHtml(spec: ErrorVideoSpec, assets: RenderAssets): string {
  const tone: ToneStyle | undefined = TONES[spec.tone]
  if (!tone) {
    throw new Error(`Unsupported tone "${spec.tone}" for ${spec.slug}`)
  }
  const stepsHtml = spec.steps
    .map(
      (step, index) => `
        <div class="step-row">
          <div class="step-num">${index + 1}</div>
          <div class="step-text">${escapeHtml(step)}</div>
        </div>`,
    )
    .join('')

  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<style>
  @font-face {
    font-family: 'Geist';
    src: url('data:font/woff2;base64,${assets.geistSans}') format('woff2');
    font-weight: 100 900;
    font-style: normal;
  }
  @font-face {
    font-family: 'Geist Mono';
    src: url('data:font/woff2;base64,${assets.geistMono}') format('woff2');
    font-weight: 100 900;
    font-style: normal;
  }
  * { box-sizing: border-box; margin: 0; padding: 0; }
  html, body {
    width: 1280px;
    height: 720px;
    overflow: hidden;
    background: #101215;
    color: #eceef1;
    font-family: 'Geist', -apple-system, BlinkMacSystemFont, sans-serif;
    -webkit-font-smoothing: antialiased;
  }
  .canvas {
    position: relative;
    width: 1280px;
    height: 720px;
    padding: 64px 72px;
    display: flex;
    flex-direction: column;
    justify-content: space-between;
    background:
      radial-gradient(640px 520px at 14% 12%, rgba(178, 211, 240, 0.17) 0%, rgba(178, 211, 240, 0.06) 44%, rgba(16, 18, 21, 0) 78%),
      radial-gradient(540px 440px at 84% 78%, rgb(${tone.glowRgb} / 0.10) 0%, rgb(${tone.glowRgb} / 0.03) 48%, rgba(16, 18, 21, 0) 78%),
      linear-gradient(145deg, #16181c 0%, #111316 52%, #0c0d10 100%);
  }
  .topbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 14px;
  }
  .brand-logo {
    width: 38px;
    height: 38px;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .brand-logo svg {
    width: 38px;
    height: 38px;
  }
  .brand-name {
    font-size: 31px;
    font-weight: 600;
    letter-spacing: -0.025em;
    color: #f3f5f8;
  }
  .context-pill {
    padding: 8px 16px;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.045);
    border: 1px solid rgba(255, 255, 255, 0.08);
    color: #a9b1bc;
    font-size: 15px;
    font-weight: 500;
    letter-spacing: 0.01em;
  }
  .main {
    display: grid;
    grid-template-columns: 1.18fr 0.88fr;
    gap: 54px;
    align-items: center;
    margin: 6px 0;
  }
  .left {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }
  .status-badge {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    padding: 8px 16px;
    border-radius: 999px;
    background: ${tone.badgeBg};
    border: 1px solid ${tone.badgeBorder};
    color: ${tone.accent};
    font-size: 14px;
    font-weight: 600;
    letter-spacing: 0.08em;
    margin-bottom: 24px;
  }
  .status-badge svg {
    width: 18px;
    height: 18px;
    flex-shrink: 0;
  }
  h1 {
    font-size: 56px;
    line-height: 1.09;
    font-weight: 650;
    letter-spacing: -0.03em;
    margin-bottom: 20px;
  }
  .headline-primary {
    display: block;
    color: #f3f5f8;
  }
  .headline-accent {
    display: block;
    color: ${tone.accent};
  }
  .subtitle {
    font-size: 22px;
    line-height: 1.48;
    font-weight: 420;
    color: #9ba5b4;
    max-width: 580px;
  }
  .card {
    background: rgba(28, 30, 34, 0.94);
    border: 1px solid rgba(255, 255, 255, 0.085);
    border-radius: 22px;
    padding: 26px;
    box-shadow: 0 24px 52px -20px rgba(0, 0, 0, 0.78), inset 0 1px 0 rgba(255, 255, 255, 0.08);
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .card-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 4px 4px;
  }
  .card-title {
    font-size: 13px;
    font-weight: 600;
    letter-spacing: 0.1em;
    color: #8f98a6;
  }
  .card-dot {
    width: 9px;
    height: 9px;
    border-radius: 999px;
    background: ${tone.accent};
    box-shadow: 0 0 12px rgb(${tone.glowRgb} / 0.6);
  }
  .step-row {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 15px 16px;
    border-radius: 14px;
    background: #23252a;
    border: 1px solid rgba(255, 255, 255, 0.06);
  }
  .step-num {
    width: 28px;
    height: 28px;
    border-radius: 9px;
    background: rgba(178, 211, 240, 0.12);
    border: 1px solid rgba(178, 211, 240, 0.24);
    color: #b2d3f0;
    font-family: 'Geist Mono', monospace;
    font-size: 14px;
    font-weight: 600;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .step-text {
    font-size: 17px;
    line-height: 1.35;
    font-weight: 480;
    color: #e6e9ee;
  }
  .card-bars {
    display: grid;
    grid-template-columns: 1.8fr 1.2fr 1.2fr 1fr 0.9fr;
    gap: 8px;
    margin-top: 4px;
    padding: 2px 2px 0;
  }
  .card-bar {
    height: 7px;
    border-radius: 999px;
    opacity: 0.9;
  }
  .footer {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .chips {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .chip {
    padding: 9px 18px;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.045);
    border: 1px solid rgba(255, 255, 255, 0.075);
    color: #b2d3f0;
    font-size: 15px;
    font-weight: 500;
  }
  .error-code {
    font-family: 'Geist Mono', monospace;
    font-size: 14px;
    font-weight: 500;
    letter-spacing: 0.05em;
    color: #8f98a6;
  }
  .error-code span {
    color: ${tone.accent};
  }
</style>
</head>
<body>
  <div class="canvas">
    <div class="topbar">
      <div class="brand">
        <div class="brand-logo">${assets.logoSvg}</div>
        <div class="brand-name">AIOSources</div>
      </div>
      <div class="context-pill">Stremio Playback</div>
    </div>

    <div class="main">
      <div class="left">
        <div class="status-badge">
          ${tone.icon}
          <span>${escapeHtml(spec.badge)}</span>
        </div>
        <h1>
          <span class="headline-primary">${escapeHtml(spec.headline[0])}</span>
          <span class="headline-accent">${escapeHtml(spec.headline[1])}</span>
        </h1>
        <p class="subtitle">${escapeHtml(spec.subtitle)}</p>
      </div>

      <div class="card">
        <div class="card-header">
          <div class="card-title">WHAT TO DO</div>
          <div class="card-dot"></div>
        </div>
        ${stepsHtml}
        <div class="card-bars">
          <div class="card-bar" style="background:#7dd3fc"></div>
          <div class="card-bar" style="background:#cbbbf2"></div>
          <div class="card-bar" style="background:#6ee7b7"></div>
          <div class="card-bar" style="background:#fcd34d"></div>
          <div class="card-bar" style="background:#f5a29b"></div>
        </div>
      </div>
    </div>

    <div class="footer">
      <div class="chips">
        <div class="chip">Stremio</div>
        <div class="chip">Debrid</div>
        <div class="chip">AIOSources</div>
      </div>
      <div class="error-code">ERROR CODE · <span>${escapeHtml(spec.slug.toUpperCase())}</span></div>
    </div>
  </div>
</body>
</html>`
}

function encodeVideo(pngPath: string, mp4Path: string): void {
  execFileSync(
    'ffmpeg',
    [
      '-y',
      '-loglevel',
      'error',
      '-loop',
      '1',
      '-framerate',
      '1',
      '-i',
      pngPath,
      '-f',
      'lavfi',
      '-i',
      'anullsrc=channel_layout=stereo:sample_rate=48000',
      '-t',
      '10',
      '-c:v',
      'libx264',
      '-tune',
      'stillimage',
      '-preset',
      'veryslow',
      '-profile:v',
      'baseline',
      '-level',
      '3.1',
      '-pix_fmt',
      'yuv420p',
      '-g',
      '30',
      '-crf',
      '24',
      '-c:a',
      'aac',
      '-b:a',
      '16k',
      '-shortest',
      '-movflags',
      '+faststart',
      mp4Path,
    ],
    { stdio: 'inherit' },
  )
}

function loadInlineSvg(filePath: string): string {
  const raw = fs.readFileSync(filePath, 'utf8')
  const start = raw.indexOf('<svg')
  const end = raw.lastIndexOf('</svg>')
  if (start === -1 || end === -1 || end < start) {
    throw new Error(`Expected an <svg> root element in ${filePath}`)
  }
  return raw.slice(start, end + '</svg>'.length).trim()
}

async function main(): Promise<void> {
  const { only, previewDir } = parseArgs(process.argv.slice(2))
  const specs = JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as ErrorVideoSpec[]
  const selected = only ? specs.filter((item) => item.slug === only) : specs
  if (selected.length === 0) {
    throw new Error(`No manifest entry found for slug "${only}"`)
  }

  fs.mkdirSync(outputDir, { recursive: true })
  if (previewDir) {
    fs.mkdirSync(previewDir, { recursive: true })
  }

  const require = createRequire(new URL('../web/package.json', import.meta.url))
  const { chromium } = require('playwright-core') as typeof PlaywrightCore

  const assets: RenderAssets = {
    geistSans: fs.readFileSync(geistSansPath).toString('base64'),
    geistMono: fs.readFileSync(geistMonoPath).toString('base64'),
    logoSvg: loadInlineSvg(logoSvgPath),
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'aiosources-error-videos-'))
  const browser = await chromium.launch()
  try {
    const page = await browser.newPage({
      viewport: { width: 1280, height: 720 },
      deviceScaleFactor: 1,
    })
    for (const spec of selected) {
      await page.setContent(renderHtml(spec, assets), { waitUntil: 'load' })
      await page.evaluate(() => document.fonts.ready)
      const pngPath = previewDir
        ? path.join(previewDir, `${spec.slug}.png`)
        : path.join(tmpDir, `${spec.slug}.png`)
      await page.screenshot({ path: pngPath })
      const mp4Path = path.join(outputDir, `${spec.slug}.mp4`)
      encodeVideo(pngPath, mp4Path)
      const size = fs.statSync(mp4Path).size
      console.log(`Generated ${path.relative(repoRoot, mp4Path)} (${size} bytes)`)
    }
  } finally {
    await browser.close()
    fs.rmSync(tmpDir, { recursive: true, force: true })
  }
}

main().catch((err: unknown) => {
  console.error(err)
  process.exit(1)
})
