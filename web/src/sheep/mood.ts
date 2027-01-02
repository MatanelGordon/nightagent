// The mood of a sheep: pure functions, no DOM, no three.js.
// A click raises the level by one (at most 5); the sheep calms down by one
// level every 8 s. `since` is the time of the last change, in milliseconds.

export type Mood = { level: number; since: number };

export type Eye = 'closed' | 'half' | 'open' | 'wide';
export type Look = { wool: string; eye: Eye; brow: number; speed: number };

export const maxLevel = 5;
export const decayMs = 8000;

export const calm: Mood = { level: 0, since: 0 };

/** The mood after the decay up to `at`; time going backwards changes nothing. */
export function moodAt(mood: Mood, at: number): Mood {
  if (mood.level <= 0 || at <= mood.since) return mood;
  const lost = Math.floor((at - mood.since) / decayMs);
  if (lost === 0) return mood;
  return { level: Math.max(0, mood.level - lost), since: mood.since + lost * decayMs };
}

/** One click: decay up to `at`, then one level up, never above 5. */
export function anger(mood: Mood, at: number): Mood {
  const now = moodAt(mood, at);
  return { level: Math.min(maxLevel, now.level + 1), since: Math.max(at, now.since) };
}

function clampLevel(level: number): number {
  if (!Number.isFinite(level)) return 0;
  return Math.min(maxLevel, Math.max(0, Math.round(level)));
}

const names = [
  'asleep on its feet',
  'awake',
  'annoyed',
  'angry',
  'furious',
  'seeing red',
];

/** A word for the level, so a mood is never shown by colour alone. */
export function moodName(level: number): string {
  return names[clampLevel(level)];
}

// Scene colours (like the stones of the Moon page), not theme tokens:
// moonlight white at 0 up to an angry red at 5.
const wools = ['#eef1f8', '#f0e6e6', '#f0cfc8', '#e8a598', '#d9705f', '#c0392b'];
const eyes: Eye[] = ['closed', 'half', 'open', 'open', 'wide', 'wide'];

/** How a level looks: wool colour, eyes, brow (0 to 1) and speed (1 to 2.2). */
export function moodLook(level: number): Look {
  const l = clampLevel(level);
  return {
    wool: wools[l],
    eye: eyes[l],
    brow: l / maxLevel,
    speed: 1 + (1.2 * l) / maxLevel,
  };
}
