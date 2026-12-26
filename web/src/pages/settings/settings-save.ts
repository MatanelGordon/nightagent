import { APIError, requestJSON } from '../../lib/api';
import { MODEL_SECRET_MASK as SECRET_MASK } from '../../lib/models';
import { readQueue, readStatus } from '../../lib/page-reads';
import type { QueueState } from '../../lib/queue';
import type { StartState } from '../../lib/runs';
import type { SettingsValues } from './metadata';

type Saved = { values: SettingsValues; etag: string };
// hidden: the service does not show the value, so nobody can compare or show it here.
export type SettingChange = { key: string; latest: unknown; mine: unknown; hidden: boolean };
export type SaveQuestion<T> =
  | { waiting: { queue: QueueState; start?: StartState } }
  | { conflict: { latest: T; changes: SettingChange[] } };

export function clone<T>(value: T): T { return JSON.parse(JSON.stringify(value)); }
export function same(left: unknown, right: unknown) { return JSON.stringify(left) === JSON.stringify(right); }
export function valueIn(values: SettingsValues, key: string) { const [group, name] = key.split('.'); return values[group]?.[name]; }

// withValues answers values with those of keys taken from draft.
export function withValues(values: SettingsValues, draft: SettingsValues, keys: string[]): SettingsValues {
  const result = clone(values);
  for (const key of keys) {
    const [group, name] = key.split('.');
    (result[group] ||= {})[name] = clone(valueIn(draft, key));
  }
  return result;
}

// changesIn lists the settings of body that say something else now than when they were read, and something else than body.
function changesIn(body: SettingsValues, read: SettingsValues, latest: SettingsValues): SettingChange[] {
  return Object.entries(body).flatMap(([group, items]) => Object.entries(items).map(([name, mine]) => {
    const key = `${group}.${name}`;
    const now = valueIn(latest, key);
    return { key, latest: now, mine, hidden: [now, valueIn(read, key)].includes(SECRET_MASK) };
  })).filter(({ key, latest: now, mine }) => now === SECRET_MASK || !same(now, valueIn(read, key)) && !same(now, mine));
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
  const changes = changesIn(draft, read.values, latest.values);
  if (changes.length) return { conflict: { latest, changes } };
  // Only retry submitted values that the form still asks to save.
  const retry = keys.filter((key) => same(valueIn(submitted, key), valueIn(draft, key)));
  return retry.length ? put(latest.etag, retry) : { saved: latest, sent: retry };
}
