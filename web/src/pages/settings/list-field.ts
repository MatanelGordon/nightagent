// A list setting as text: one entry per line. Empty lines are no entries; the spaces of an argument stay.
export const listText = (value: unknown) => (Array.isArray(value) ? value : []).join('\n');

export function parseList(text: string, numbers: boolean): Array<string | number> {
  return text.split('\n').flatMap((entry, index): Array<string | number> => {
    if (!numbers) return entry ? [entry] : [];
    const line = entry.trim();
    if (!line) return [];
    if (!/^-?\d+$/.test(line)) throw new Error(`line ${index + 1} is not a whole number: ${line}`);
    return [Number(line)];
  });
}
