// The colours of the SQL editor. Monaco takes only colours such as #A3A7C7 and cannot read a variable, so each
// one is worked out from the variables of the page when an editor opens, and a theme reaches the editor too.

const plain = (name: string) => `var(--color-${name})`;
const mix = (first: string, share: number, second: string) => `color-mix(in srgb, ${plain(first)} ${share}%, ${plain(second)})`;

// Each colour as CSS says it, and as it is without a theme, which is used where it cannot be worked out.
const tokens: Record<string, [css: string, builtIn: string]> = {
  keyword: [plain('accent'), 'F2B84B'], type: [plain('bad'), 'FFA1A9'], predefined: [plain('info'), '9B9FFF'],
  string: [mix('ok', 77, 'fg'), '73E3A8'], 'string.binary': [plain('warn'), 'FFD37D'], number: [plain('warn'), 'FFD37D'],
  comment: [mix('muted', 50, 'faint'), '8A8FB8'], 'identifier.quoted': [mix('fg', 56, 'info'), 'C8CCEF'],
  variable: [plain('bad'), 'FFA1A9'], operator: [plain('muted'), 'A3A7C7'], delimiter: [plain('muted'), 'A3A7C7']
};
const colors: Record<string, [css: string, builtIn: string]> = {
  'editor.background': [mix('ink-900', 50, 'ink-850'), '0F1229'], 'editor.lineHighlightBackground': [plain('ink-800'), '161936'],
  'editorLineNumber.foreground': [mix('faint', 78, 'ink-900'), '5A6090'], 'editorLineNumber.activeForeground': [plain('muted'), 'A3A7C7'],
  'editorCursor.foreground': [plain('accent'), 'F2B84B'], 'editor.selectionBackground': [plain('line-strong'), '3A416C']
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
