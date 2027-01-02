import type { Project } from './api';

export type DaysLeft = {
  // The words after "Temporary · ", such as "5 days left".
  words: string;
  // The end is near: the service has warned.
  warned: boolean;
  // Why the days do not count now, as full sentences.
  held: string[];
  // The end has passed.
  over?: boolean;
};

const DAY = 24 * 60 * 60 * 1000;

// What a temporary project says about its time. It is null for a project that is not temporary.
export function daysLeft(project: Pick<Project, 'temporary' | 'status'>, now: Date): DaysLeft | null {
  if (!project.temporary) return null;
  const { held = [], trash_at: trashAt, warned = false } = project.status;
  if (held.length) return { words: 'days not counting', warned: false, held };
  const end = trashAt ? Date.parse(trashAt) : NaN;
  if (Number.isNaN(end)) return { words: 'not counted yet', warned: false, held: [] };
  const left = end - now.getTime();
  if (left <= 0) return { words: 'Time is over', warned, held: [], over: true };
  const days = Math.ceil(left / DAY);
  return { words: `${days} ${days === 1 ? 'day' : 'days'} left`, warned, held: [] };
}

// The words of the warning are said in letters too, not by the colour only.
export const saying = (left: DaysLeft) => left.warned && !left.over ? `${left.words} · ending soon` : left.words;
