// The colours of the SQL editor. Monaco takes only colours such as #AAB7D8 and cannot read a variable, so each
// one is worked out from the variables of the page when an editor opens, and a theme reaches the editor too.
// The built-in values are the night palette of tokens.css (a mix is worked out in sRGB, as the browser does).

const plain = (name: string) => `var(--color-${name})`;
const mix = (first: string, share: number, second: string) => `color-mix(in srgb, ${plain(first)} ${share}%, ${plain(second)})`;

// Each colour as CSS says it, and as it is without a theme, which is used where it cannot be worked out.
const tokens: Record<string, [css: string, builtIn: string]> = {
  keyword: [plain('accent'), '8FDCFF'], type: [plain('bad'), 'FF8592'], predefined: [plain('info'), 'A5B4FF'],
  string: [mix('ok', 77, 'fg'), '7FE0C0'], 'string.binary': [plain('warn'), 'F2CF9A'], number: [plain('warn'), 'F2CF9A'],
  comment: [mix('muted', 50, 'faint'), '9BA8CD'], 'identifier.quoted': [mix('fg', 56, 'info'), 'CBD5FD'],
  variable: [plain('bad'), 'FF8592'], operator: [plain('muted'), 'AAB7D8'], delimiter: [plain('muted'), 'AAB7D8']
};
const colors: Record<string, [css: string, builtIn: string]> = {
  'editor.background': [mix('ink-900', 50, 'ink-850'), '0A0F1C'], 'editor.lineHighlightBackground': [plain('ink-800'), '101830'],
  'editorLineNumber.foreground': [mix('faint', 78, 'ink-900'), '6E7A9D'], 'editorLineNumber.activeForeground': [plain('muted'), 'AAB7D8'],
  'editorCursor.foreground': [plain('accent'), '8FDCFF'], 'editor.selectionBackground': [plain('line-strong'), '5D74B4']
};

/** hexOf is a colour that getComputedStyle answered, rgb(1, 2, 3) or color(srgb 0.1 0.2 0.3), as 010203. */
export function hexOf(computed: string) {
  const parts = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(computed)?.slice(1).map(Number)
    ?? /^color\(srgb ([\d.]+) ([\d.]+) ([\d.]+)\)$/.exec(computed)?.slice(1).map((part) => Math.round(Number(part) * 255));
  return parts?.map((part) => part.toString(16).padStart(2, '0')).join('').toUpperCase();
}

/** editorTheme is the theme of the SQL editor in the colours that the page has now. */
export function editorTheme() {
  // Without the variables of app.css, as in a test, nothing can be worked out.
  const themed = getComputedStyle(document.documentElement).getPropertyValue('--color-accent').trim() !== '';
  const probe = document.body.appendChild(document.createElement('i'));
  const read = ([css, builtIn]: [string, string]) => { probe.style.color = css; return themed && hexOf(getComputedStyle(probe).color) || builtIn; };
  const theme = {
    base: 'vs-dark', inherit: true,
    rules: Object.entries(tokens).map(([token, color]) => ({ token, foreground: read(color), ...(token === 'comment' ? { fontStyle: 'italic' } : {}) })),
    colors: Object.fromEntries(Object.entries(colors).map(([name, color]) => [name, `#${read(color)}`]))
  };
  probe.remove();
  return theme;
}
