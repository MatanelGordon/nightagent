// A list setting as text: one entry per line. Empty lines are no entries.
export const listText = (value: unknown) => (Array.isArray(value) ? value : []).join('\n');

export function parseList(text: string, numbers: boolean): Array<string | number> {
  const lines = text.split('\n').map((line) => line.trim());
  return lines.flatMap((line, index): Array<string | number> => {
    if (!line) return [];
    if (!numbers) return [line];
    if (!/^-?\d+$/.test(line)) throw new Error(`line ${index + 1} is not a whole number: ${line}`);
    return [Number(line)];
  });
}
