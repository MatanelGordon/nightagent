import { APIError, requestJSON } from '../../lib/api';
import { MODEL_SECRET_MASK as SECRET_MASK } from '../../lib/models';
import { readQueue, readStatus } from '../../lib/page-reads';
import type { QueueState } from '../../lib/queue';
import type { StartState } from '../../lib/runs';
import type { SettingsValues } from './metadata';

type Saved = { values: SettingsValues; etag: string };
// The working hours are one decision in four settings: the rows of Advanced, and the days, the start and the
// stop of Simple. Two tabs never share them out, or hours would be saved that nobody chose.
export const hoursKeys = ['schedule.windows', 'schedule.days', 'schedule.start', 'schedule.stop_after'];
// One question of a conflict, about one setting or about the four of the working hours.
// hidden: the service does not show the value, so nobody can compare or show it here.
export type SettingChange = { keys: string[]; hidden: boolean };
// mine: the settings as they were read, with what the form asks to save.
export type SaveQuestion<T> =
  | { waiting: { queue: QueueState; start?: StartState } }
  | { conflict: { latest: T; mine: SettingsValues; changes: SettingChange[] } };

export function clone<T>(value: T): T { return JSON.parse(JSON.stringify(value)); }
export function same(left: unknown, right: unknown) { return JSON.stringify(left) === JSON.stringify(right); }
export function valueIn(values: SettingsValues, key: string) { const [group, name] = key.split('.'); return values[group]?.[name]; }

// withValues answers values with those of keys taken from draft, where draft has them.
export function withValues(values: SettingsValues, draft: SettingsValues, keys: string[]): SettingsValues {
  const result = clone(values);
  for (const key of keys) {
    if (valueIn(draft, key) === undefined) continue;
    const [group, name] = key.split('.');
    (result[group] ||= {})[name] = clone(valueIn(draft, key));
  }
  return result;
}

// conflictIn lists what body decides that says something else now than when it was read, and something else
// than body. The working hours are asked as one: a change of any of their settings elsewhere is in question
// when body changes any of them, also another one.
function conflictIn(body: SettingsValues, read: SettingsValues, latest: SettingsValues) {
  const asked = Object.entries(body).flatMap(([group, items]) => Object.keys(items).map((name) => `${group}.${name}`));
  const mine = withValues(read, body, asked);
  const changes = [...new Set(asked.map((key) => hoursKeys.includes(key) ? hoursKeys : [key]))].flatMap((keys): SettingChange[] => {
    const [now, was, here] = [latest, read, mine].map((values) => keys.map((key) => valueIn(values, key)));
    const differs = now.includes(SECRET_MASK) || !same(now, was) && !same(now, here);
    return differs ? [{ keys, hidden: [...now, ...was].includes(SECRET_MASK) }] : [];
  });
  return { mine, changes };
}

async function readWaiting() {
  try {
    const [status, queue] = await Promise.all([readStatus(undefined, null), readQueue()]);
    return { queue, start: status.start };
  } catch { throw new Error('NightAgent could not read whether prompts are waiting.'); }
}

// saveSettings saves the keys changed since read. It answers with a question instead, and saves nothing, when
// prompts of the chain would be left without working hours or when the same settings changed elsewhere.
export async function saveSettings<T extends Saved>(
  read: T, submitted: SettingsValues, keys: string[], live: () => SettingsValues
): Promise<{ saved: T; sent: string[] } | SaveQuestion<T>> {
  async function put(etag: string, fields: string[]) {
    const body = withValues({}, submitted, fields);
    try { return { saved: await requestJSON<T>('settings', { method: 'PUT', body, etag }), sent: fields }; }
    catch (reason) {
      if (!(reason instanceof APIError && reason.code === 'queue_waiting')) throw reason;
      const waiting = await readWaiting();
      if (!waiting.queue.entries.length) throw new Error('The chain changed. Try saving again.');
      return { waiting };
    }
  }
  try { return await put(read.etag, keys); }
  catch (reason) { if (!(reason instanceof APIError && reason.code === 'settings_changed')) throw reason; }
  const latest = await requestJSON<T>('settings');
  const draft = live();
  const { mine, changes } = conflictIn(draft, read.values, latest.values);
  if (changes.length) return { conflict: { latest, mine, changes } };
  // Only retry submitted values that the form still asks to save.
  const retry = keys.filter((key) => same(valueIn(submitted, key), valueIn(draft, key)));
  return retry.length ? put(latest.etag, retry) : { saved: latest, sent: retry };
}
