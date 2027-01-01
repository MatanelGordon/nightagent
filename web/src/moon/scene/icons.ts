// One icon for each moon, bold enough to be cut into stone: drawn on a 24 grid with one pen of 2.8 and round ends.
// line: strokes; solid: filled shapes. The scene engraves them; the plain view draws them as SVG.
import type { IconID } from '../contracts';

export const PEN = 2.8;
export type Icon = { line: string[]; solid?: string[] };
export const icons: Record<IconID, Icon> = {
  // Runs: play, and the lines of what starts after it.
  start: { line: ['M3.2 5.8 11.2 12l-8 6.2z', 'M12.2 4.4h8.6', 'M16.8 12h4', 'M12.2 19.6h8.6'], solid: ['M3.2 5.8 11.2 12l-8 6.2z'] },
  // History: a clock that runs backwards, and in its open corner the lines of a report.
  past: { line: ['M4.6 7.4A9 9 0 0 1 20.9 10.9', 'M3.4 2.8v5h5', 'M3 12.6A9 9 0 0 0 9.4 20.6', 'M12.2 7v4.2l2.4 .4', 'M14.4 16.2h6.8', 'M14.4 21.4h4.4'] },
  // Logs: a terminal, its caret and the lines of text below it.
  logs: { line: ['M3.4 3.4 7.6 7.4l-4.2 4', 'M12.6 7.4h8', 'M3.4 15.8h17.2', 'M3.4 21h9.6'] },
  // A calendar.
  schedules: { line: ['M5.6 5.2h12.8a2 2 0 0 1 2 2v11.6a2 2 0 0 1-2 2H5.6a2 2 0 0 1-2-2V7.2a2 2 0 0 1 2-2z', 'M3.8 10.6h16.4', 'M8 2.4v3.4', 'M16 2.4v3.4'], solid: ['M12.6 13.6h4v3.8h-4z'] },
  // A folder.
  projects: { line: ['M3.2 18V6.4a1.8 1.8 0 0 1 1.8-1.8h4.4L12 7.8h7a1.8 1.8 0 0 1 1.8 1.8V18a1.8 1.8 0 0 1-1.8 1.8H5A1.8 1.8 0 0 1 3.2 18z', 'M3.6 12.2h16.8'] }
};

export const iconSvg = (id: IconID, more = ''): string => `<svg class="cut" viewBox="0 0 24 24" aria-hidden="true">${more}${icons[id].line.map((d) => `<path d="${d}"/>`).join('')}${(icons[id].solid ?? []).map((d) => `<path class="solid" d="${d}"/>`).join('')}</svg>`;
