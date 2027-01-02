import { sourcePlace, storedSource, type QueueState } from '../../lib/queue';
import { SOURCE_SECRET_MASK, type Source, type SourceDraft, type SourceField, type SourceHealth, type SourceKind, type SourceList } from '../../lib/sources';
import { submittedFields } from './field-utils';

export function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function draftFrom(source: Source): SourceDraft {
  const { builtin: _builtin, environment: _environment, status: _status, ...draft } = clone(source);
  return draft;
}

// startsReadOnly says whether a new source of a kind starts with Read only on. An SFTP source does: the
// owner turns it off once the server is set up for writing. It is only the start; the switch is free.
export const startsReadOnly = (name: string) => name === 'sftp';

// The snapshot a source goes back to when Read only is turned off. An SFTP source that was made read only
// has "keep", which it never chose: writing, it removes what a start has taken, as the other kinds do.
export const snapshotAfterReadOnly = (draft: SourceDraft): string =>
  draft.kind === 'sftp' && draft.read_only && draft.snapshot === 'keep' ? 'move' : draft.snapshot;

export function newDraft(kind: SourceKind): SourceDraft {
  const readOnly = startsReadOnly(kind.name);
  return {
    id: '', kind: kind.name, name: '', enabled: true,
    schedule_by_name: false, snapshot: readOnly ? 'keep' : 'move', read_only: readOnly, timeout: '30s',
    fields: Object.fromEntries(kind.fields.map((field) => [field.key, clone(field.default)]))
  };
}

// An SFTP source signs in with a private key or with a password. The fields of the other way are not drawn,
// and they are sent empty, so a saved password never stays beside a key.
const signInFields = { key: ['key_file', 'key_env'], password: ['password'] };
export const signInOf = (draft: SourceDraft): 'key' | 'password' => draft.fields.auth === 'password' ? 'password' : 'key';

export function hiddenFields(draft: SourceDraft, kind: SourceKind | undefined): string[] {
  if (kind?.name !== 'sftp' || !kind.fields.some((field) => field.key === 'auth')) return [];
  const other = signInFields[signInOf(draft) === 'key' ? 'password' : 'key'];
  return other.filter((key) => kind.fields.some((field) => field.key === key));
}

// What the service allows for these fields of an SFTP source. It checks them itself; the form only says so earlier.
const sftpCounts: Record<string, [number, number]> = { read_connections: [1, 8], write_connections: [1, 4] };
const sftpHints: Record<string, string> = { read_connections: '1 to 8', write_connections: '1 to 4', refresh_interval: '10s to 1h' };

// formFields are the fields of a kind as the form draws them. For SFTP the way to sign in stands before its own fields.
export function formFields(draft: SourceDraft, kind: SourceKind): SourceField[] {
  if (kind.name !== 'sftp') return kind.fields;
  const hidden = hiddenFields(draft, kind);
  const shown = kind.fields.filter((field) => !hidden.includes(field.key)).map((field) => {
    const hint = sftpHints[field.key];
    return hint && !field.help.includes(hint) ? { ...field, help: `${field.help} From ${hint}.`.trim() } : field;
  });
  const auth = shown.find((field) => field.key === 'auth');
  const rest = shown.filter((field) => field !== auth);
  const at = rest.findIndex((field) => Object.values(signInFields).flat().includes(field.key));
  return auth && at >= 0 ? [...rest.slice(0, at), auth, ...rest.slice(at)] : shown;
}

function boundProblem(kind: string, key: string, value: string): string {
  if (kind !== 'sftp') return '';
  const count = sftpCounts[key];
  if (count) return Number.isInteger(Number(value)) && Number(value) >= count[0] && Number(value) <= count[1] ? '' : `Use a whole number from ${count[0]} to ${count[1]}.`;
  if (key !== 'refresh_interval') return '';
  return seconds(value) >= 10 && seconds(value) <= 3600 ? '' : 'Use a time from 10s to 1h.';
}

export function submittedSource(draft: SourceDraft, list: SourceList): SourceDraft {
  const hidden = hiddenFields(draft, list.kinds.find((item) => item.name === draft.kind));
  if (!hidden.length) return submittedFields(draft, list);
  return submittedFields({ ...draft, fields: { ...draft.fields, ...Object.fromEntries(hidden.map((key) => [key, ''])) } }, list);
}

export function connectionKey(draft: SourceDraft): string {
  return JSON.stringify({
    id: draft.id, kind: draft.kind, fields: draft.fields,
    read_only: draft.read_only, timeout: draft.timeout
  });
}

// mergeDraft puts what was typed on top of the source as it is now: a value that was not touched since base,
// or that the environment sets, comes from live.
export function mergeDraft(base: SourceDraft, typed: SourceDraft, live: Source): SourceDraft {
  const merge = <T extends object>(before: T, mine: T, now: T): T => Object.fromEntries(
    Object.entries(now).map(([key, value]) => {
      const own = mine[key as keyof T];
      return [key, live.environment[key] || same(before[key as keyof T], own) ? value : own];
    })
  ) as T;
  const next = draftFrom(live);
  return { ...merge(base, typed, next), fields: merge(base.fields, typed.fields, next.fields) };
}

// The service writes one minute as 1m0s, so a time limit may have several parts.
export function seconds(text: string): number {
  const units: Record<string, number> = { ms: 0.001, s: 1, m: 60, h: 3600 };
  if (!/^(\d+(\.\d+)?(ms|s|m|h))+$/.test(text)) return NaN;
  return [...text.matchAll(/(\d+(?:\.\d+)?)(ms|s|m|h)/g)].reduce((total, [, amount, unit]) => total + Number(amount) * units[unit], 0);
}

// cleared names the saved keys that are to be removed, so an empty one is not a forgotten one.
export function draftProblems(draft: SourceDraft, baseline: SourceDraft, list: SourceList, isNew: boolean, cleared: Record<string, boolean>): Record<string, string> {
  const problems: Record<string, string> = {};
  if (!draft.name.trim()) problems.name = 'Give this source a name.';
  if (isNew && !/^[a-z][a-z0-9-]{0,31}$/.test(draft.id)) problems.id = 'Start with a letter, then use lowercase letters, digits and hyphens, at most 32.';
  else if (isNew && list.items.some((item) => item.id === draft.id)) problems.id = 'A source with this ID already exists.';
  if (list.items.some((item) => item.builtin && item.id === draft.id)) return { ...problems, ...timeProblem(draft) };
  const kind = list.kinds.find((item) => item.name === draft.kind);
  const hidden = hiddenFields(draft, kind);
  for (const field of kind?.fields ?? []) {
    if (hidden.includes(field.key)) continue;
    const value = String(draft.fields[field.key] ?? '').trim();
    const problem = value ? boundProblem(draft.kind, field.key, value) : '';
    if (problem) problems[field.key] = problem;
    // Nothing is written to a read-only source, so an answers folder there is a mistake the service refuses too.
    if (value && draft.kind === 'sftp' && field.key === 'outputs' && draft.read_only) problems.outputs = 'Leave it empty while the source is read only.';
    if (value) continue;
    if (field.secret && baseline.fields[field.key] === SOURCE_SECRET_MASK && !cleared[field.key]) problems[field.key] = 'Type the new value, or keep the old one.';
    // The password is only drawn for an SFTP source that signs in with it.
    else if (field.required || draft.kind === 'sftp' && field.key === 'password') problems[field.key] = `${field.label} is needed.`;
  }
  return { ...problems, ...timeProblem(draft) };
}

function timeProblem(draft: SourceDraft): Record<string, string> {
  const limit = seconds(draft.timeout.trim());
  return limit >= 5 && limit <= 300 ? {} : { timeout: 'Use a time from 5s to 5m.' };
}

// refusedField finds the field in a refusal such as "sources.team.inbox must be a relative folder".
export function refusedField(message: string, draft: SourceDraft, kind: SourceKind): Record<string, string> {
  const start = `sources.${draft.id}`;
  if (message.startsWith(`${start} anonymous access`) && kind.fields.some((field) => field.key === 'access_key_id')) {
    return { access_key_id: 'Without keys the source must be read only. Turn that on below, or give keys.' };
  }
  if (!message.startsWith(`${start}.`)) return {};
  const [, key, rest] = /^([a-z_]+)[\s:]+(.*)$/s.exec(message.slice(start.length + 1)) ?? [];
  const labels: Record<string, string> = { id: 'ID', name: 'Name', timeout: 'Time limit', read_only: 'Read only', ...Object.fromEntries(kind.fields.map((field) => [field.key, field.label])) };
  return key && labels[key] ? { [key]: `${labels[key]} ${rest}`.replace(/\.?$/, '.') } : {};
}

// changeNote says what somebody else changed about a source, or that it is another one now under the same ID.
export function changeNote(before: Source, after: Source, list: SourceList): string {
  const fields = [...new Set([before.kind, after.kind])].flatMap((name) => list.kinds.find((item) => item.name === name)?.fields ?? []);
  const labels = [
    ...([['name', 'Name'], ['kind', 'Kind'], ['enabled', 'On'], ['schedule_by_name', 'By name'], ['snapshot', 'After a start'], ['read_only', 'Read only'], ['timeout', 'Time limit']] as const)
      .filter(([key]) => !same(before[key], after[key])).map(([, label]) => label),
    ...fields.filter((field) => !same(before.fields[field.key], after.fields[field.key])).map((field) => field.label)
  ];
  if (!labels.length) return `${after.name} itself is as before.`;
  const place = sourcePlace(after, 'inbox');
  return `${before.name} is now ${after.name}${place ? ` at ${place}` : ''}, ${after.enabled ? 'on' : 'off'}. Different: ${[...new Set(labels)].join(', ')}.`;
}

export const queuedFrom = (queue: QueueState, source: Source): string[] =>
  queue.entries.filter((entry) => storedSource(entry.source) === storedSource(source.id)).map((entry) => entry.name);

export function problemText(reason: unknown): string {
  return (reason instanceof Error ? reason.message : String(reason)).replace(/\.\s*$/, '');
}

export function idFromName(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^[^a-z]+/, '').slice(0, 32).replace(/-+$/, '');
}

export const healthOf = (source: Source): SourceHealth => source.enabled ? source.status.health : 'off';

export function healthLabel(health: SourceHealth): string {
  return ({ off: 'Off', unknown: 'Not read yet', ok: 'OK', slow: 'Slow', down: 'Down' })[health];
}

export function healthDot(health: SourceHealth): string {
  return ({ off: 'bg-faint', unknown: 'bg-faint', ok: 'bg-ok', slow: 'bg-warn', down: 'bg-bad' })[health];
}

export function checkLabel(name: string): string {
  return ({
    reach: 'Reach the source', sign_in: 'Sign in', list: 'List waiting prompts',
    write: 'Write a test file', outputs: 'Write to the answers place'
  } as Record<string, string>)[name] ?? name.replaceAll('_', ' ').replace(/^./, (letter) => letter.toUpperCase());
}

export { plural } from '../../lib/format';
