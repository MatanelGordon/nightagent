// The theme of the page is a style sheet: index.html links theme.css, which the service answers with the saved
// theme. Settings shows another one before it is saved by adding a second sheet after it.

export type ThemeColors = { ground: string; panel: string; text: string; accent: string };
export type Theme = { name: string; title: string; colors: ThemeColors; radius: string };

/** The look without a theme, as tokens.css says it. */
export const builtInTheme: Theme = { name: '', title: 'NightAgent', colors: { ground: '#080c18', panel: '#101830', text: '#e9effc', accent: '#8fdcff' }, radius: '6px' };

const sheets = () => [...document.querySelectorAll<HTMLLinkElement>('link[data-theme-sheet]')];

/** matchBrowserFrame gives the browser's own frame the colour of the page's ground. */
export function matchBrowserFrame() {
  const ground = getComputedStyle(document.documentElement).getPropertyValue('--color-ink-900').trim();
  if (ground) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', ground);
}

/** showTheme puts the theme of that name on the whole page, and '' the built-in look. The sheet before stays
 * until the new one has arrived, so the page never flashes in other colours. */
export function showTheme(name: string) {
  const before = sheets();
  const last = before.at(-1);
  if (!last || last.dataset.themeName === name) return;
  const next = document.createElement('link');
  next.rel = 'stylesheet';
  next.href = `./theme.css?name=${encodeURIComponent(name)}`;
  next.dataset.themeSheet = '';
  next.dataset.themeName = name;
  next.addEventListener('load', () => { before.forEach((sheet) => sheet.remove()); matchBrowserFrame(); });
  next.addEventListener('error', () => next.remove());
  last.after(next);
}
