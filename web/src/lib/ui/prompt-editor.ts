/** The number of lines, as a text field counts them: an empty text has one. */
export function lineCount(text: string): number {
  return text.split(/\r\n?|\n/).length;
}

/** The line and column, both from 1, of an offset into the value of a text field (its line ends are \n). */
export function cursorAt(text: string, offset: number): { line: number; column: number } {
  const before = text.slice(0, offset);
  return { line: lineCount(before), column: before.length - before.lastIndexOf('\n') };
}

/** The file name in the title bar: a new prompt has none yet, and a typed name gets its .md when it is saved. */
export function fileTitle(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return 'untitled.md';
  return /\.md$/i.test(trimmed) ? trimmed : `${trimmed}.md`;
}
