export const accentPresets = [
  {
    id: 'sky',
    label: 'Mist',
    primary: '#b2d3f0',
    secondary: '#cbbbf2',
    primaryForeground: '#102336',
    glow: '178 211 240',
    htmlBackground: '#181d22',
    selection: '#2b4459',
  },
  {
    id: 'peach',
    label: 'Peach',
    primary: '#f2bfa0',
    secondary: '#87cabc',
    primaryForeground: '#2e190e',
    glow: '242 191 160',
    htmlBackground: '#211b17',
    selection: '#593b29',
  },
  {
    id: 'butter',
    label: 'Butter',
    primary: '#efe0a3',
    secondary: '#b2d3f0',
    primaryForeground: '#2b240c',
    glow: '239 224 163',
    htmlBackground: '#201e17',
    selection: '#524722',
  },
  {
    id: 'blush',
    label: 'Blush',
    primary: '#f0bccb',
    secondary: '#87cabc',
    primaryForeground: '#30131c',
    glow: '240 188 203',
    htmlBackground: '#21191c',
    selection: '#593240',
  },
  {
    id: 'lavender',
    label: 'Lavender',
    primary: '#cbbbf2',
    secondary: '#f2bfa0',
    primaryForeground: '#1e1433',
    glow: '203 187 242',
    htmlBackground: '#1b1922',
    selection: '#433563',
  },
  {
    id: 'coral',
    label: 'Coral',
    primary: '#f0b3a8',
    secondary: '#b2d3f0',
    primaryForeground: '#301511',
    glow: '240 179 168',
    htmlBackground: '#211918',
    selection: '#59312a',
  },
  {
    id: 'mint',
    label: 'Mint',
    primary: '#87cabc',
    secondary: '#cbbbf2',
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

export function applyAccentPresetToDocument(preset: AccentPreset) {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  root.style.setProperty('--primary', preset.primary)
  root.style.setProperty('--chart-accent-2', preset.secondary)
  root.style.setProperty('--primary-foreground', preset.primaryForeground)
  root.style.setProperty('--accent-glow', preset.glow)
  root.style.setProperty('--html-background', preset.htmlBackground)
  root.style.setProperty('--selection-bg', preset.selection)
  const themeColor = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
  if (themeColor) themeColor.content = preset.htmlBackground
}
