export const accentPresets = [
  {
    id: 'sky',
    label: 'Mist',
    primary: '#b2d3f0',
    primaryForeground: '#102336',
    glow: '178 211 240',
    htmlBackground: '#181d22',
    selection: '#2b4459',
  },
  {
    id: 'peach',
    label: 'Peach',
    primary: '#f2bfa0',
    primaryForeground: '#2e190e',
    glow: '242 191 160',
    htmlBackground: '#211b17',
    selection: '#593b29',
  },
  {
    id: 'butter',
    label: 'Butter',
    primary: '#efe0a3',
    primaryForeground: '#2b240c',
    glow: '239 224 163',
    htmlBackground: '#201e17',
    selection: '#524722',
  },
  {
    id: 'blush',
    label: 'Blush',
    primary: '#f0bccb',
    primaryForeground: '#30131c',
    glow: '240 188 203',
    htmlBackground: '#21191c',
    selection: '#593240',
  },
  {
    id: 'lavender',
    label: 'Lavender',
    primary: '#cbbbf2',
    primaryForeground: '#1e1433',
    glow: '203 187 242',
    htmlBackground: '#1b1922',
    selection: '#433563',
  },
  {
    id: 'coral',
    label: 'Coral',
    primary: '#f0b3a8',
    primaryForeground: '#301511',
    glow: '240 179 168',
    htmlBackground: '#211918',
    selection: '#59312a',
  },
  {
    id: 'mint',
    label: 'Mint',
    primary: '#87cabc',
    primaryForeground: '#102e2a',
    glow: '135 202 188',
    htmlBackground: '#1a2120',
    selection: '#38574f',
  },
] as const

export type AccentPreset = (typeof accentPresets)[number]
export type AccentPresetID = AccentPreset['id']
export type AccentColorPreference = AccentPresetID | 'random'

export const defaultAccentColor: AccentColorPreference = 'sky'

const databaseIconPath =
  'M128,24C74.17,24,32,48.6,32,80v96c0,31.4,42.17,56,96,56s96-24.6,96-56V80C224,48.6,181.83,24,128,24Zm80,104c0,9.62-7.88,19.43-21.61,26.92C170.93,163.35,150.19,168,128,168s-42.93-4.65-58.39-13.08C55.88,147.43,48,137.62,48,128V111.36c17.06,15,46.23,24.64,80,24.64s62.94-9.68,80-24.64ZM69.61,53.08C85.07,44.65,105.81,40,128,40s42.93,4.65,58.39,13.08C200.12,60.57,208,70.38,208,80s-7.88,19.43-21.61,26.92C170.93,115.35,150.19,120,128,120s-42.93-4.65-58.39-13.08C55.88,99.43,48,89.62,48,80S55.88,60.57,69.61,53.08ZM186.39,202.92C170.93,211.35,150.19,216,128,216s-42.93-4.65-58.39-13.08C55.88,195.43,48,185.62,48,176V159.36c17.06,15,46.23,24.64,80,24.64s62.94-9.68,80-24.64V176C208,185.62,200.12,195.43,186.39,202.92Z'

const presetsByID = new Map<AccentPresetID, AccentPreset>(
  accentPresets.map((preset) => [preset.id, preset]),
)

export function isAccentPresetID(value: unknown): value is AccentPresetID {
  return typeof value === 'string' && presetsByID.has(value as AccentPresetID)
}

export function isAccentColorPreference(value: unknown): value is AccentColorPreference {
  return value === 'random' || isAccentPresetID(value)
}

export function accentPresetByID(id: AccentPresetID): AccentPreset {
  return presetsByID.get(id) ?? accentPresets[0]
}

export function pickRandomAccentPreset(
  exclude?: AccentPresetID,
  random: () => number = Math.random,
): AccentPreset {
  const candidates = exclude
    ? accentPresets.filter((preset) => preset.id !== exclude)
    : accentPresets
  const pool = candidates.length > 0 ? candidates : accentPresets
  const raw = random()
  const clamped = Number.isFinite(raw) ? Math.min(Math.max(raw, 0), 0.999999999) : 0
  return pool[Math.floor(clamped * pool.length)]
}

export function faviconHrefForAccent(preset: AccentPreset): string {
  if (preset.id === defaultAccentColor) return '/favicon.svg'
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" fill="${preset.primary}"><path d="${databaseIconPath}"/></svg>`
  return `data:image/svg+xml,${encodeURIComponent(svg)}`
}

export function applyAccentPresetToDocument(preset: AccentPreset) {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  root.style.setProperty('--primary', preset.primary)
  root.style.setProperty('--primary-foreground', preset.primaryForeground)
  root.style.setProperty('--accent-glow', preset.glow)
  root.style.setProperty('--html-background', preset.htmlBackground)
  root.style.setProperty('--selection-bg', preset.selection)
  const themeColor = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
  if (themeColor) themeColor.content = preset.htmlBackground
  const favicon = document.querySelector<HTMLLinkElement>('link[rel="icon"][type="image/svg+xml"]')
  const faviconHref = faviconHrefForAccent(preset)
  if (favicon && favicon.getAttribute('href') !== faviconHref) {
    favicon.setAttribute('href', faviconHref)
  }
}
