// Parse RKE2 version string like "v1.30.2+rke2r1"
export function parseMinor(version: string): number {
  const match = version.match(/^v?(\d+)\.(\d+)/)
  return match ? parseInt(match[2], 10) : -1
}

export function parseMajor(version: string): number {
  const match = version.match(/^v?(\d+)/)
  return match ? parseInt(match[1], 10) : -1
}

export function minorVersionsBehind(current: string, stable: string): number {
  if (!current || !stable) return 0
  const cm = parseMinor(current)
  const sm = parseMinor(stable)
  if (cm < 0 || sm < 0) return 0
  return Math.max(0, sm - cm)
}

export function versionLabel(behind: number): { text: string; cls: string } {
  if (behind === 0) return { text: 'Up to date', cls: 'badge-green' }
  if (behind === 1) return { text: `${behind} minor behind`, cls: 'badge-yellow' }
  return { text: `${behind} minors behind`, cls: 'badge-red' }
}
