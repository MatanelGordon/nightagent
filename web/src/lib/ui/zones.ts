/** The zones of every time-zone control: UTC, the zone of the device and what the browser lists, each once, sorted. */
export function availableZones(): string[] {
  const supported = (Intl as typeof Intl & { supportedValuesOf?: (key: 'timeZone') => string[] }).supportedValuesOf?.('timeZone') ?? [];
  return [...new Set(['UTC', Intl.DateTimeFormat().resolvedOptions().timeZone, ...supported])].filter(Boolean).sort();
}
