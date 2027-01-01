// The column of each step: the length of the longest way to it from a step that waits for nothing. Parents that
// are not in the list count for nothing, and a circle, which NightAgent refuses, ends where it began.
export function depths(ids: string[], parentsOf: (id: string) => string[]): Map<string, number> {
  const all = new Set(ids);
  const known = new Map<string, number>();
  const visiting = new Set<string>();
  function depth(id: string): number {
    const found = known.get(id);
    if (found !== undefined) return found;
    if (visiting.has(id)) return 0;
    visiting.add(id);
    const before = parentsOf(id).filter((parent) => all.has(parent)).map(depth);
    visiting.delete(id);
    const value = before.length ? Math.max(...before) + 1 : 0;
    known.set(id, value);
    return value;
  }
  ids.forEach(depth);
  return known;
}
