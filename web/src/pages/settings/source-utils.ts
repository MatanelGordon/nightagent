import { sourcePlace, storedSource, type QueueState } from '../../lib/queue';
import { SOURCE_SECRET_MASK, type Source, type SourceDraft, type SourceHealth, type SourceKind, type SourceList } from '../../lib/sources';
import { submittedFields } from './field-utils';

export function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function draftFrom(source: Source): SourceDraft {
  const { builtin: _builtin, environment: _environment, status: _status, ...draft } = clone(source);
  return draft;
}

export function newDraft(kind: SourceKind): SourceDraft {
  return {
    id: '', kind: kind.name, name: '', enabled: true,
    schedule_by_name: false, snapshot: 'move', read_only: false, timeout: '30s',
    fields: Object.fromEntries(kind.fields.map((field) => [field.key, clone(field.default)]))
  };
}

export function submittedSource(draft: SourceDraft, list: SourceList): SourceDraft {
  return submittedFields(draft, list);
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
  for (const field of list.kinds.find((item) => item.name === draft.kind)?.fields ?? []) {
    const value = String(draft.fields[field.key] ?? '').trim();
    if (value) continue;
    if (field.secret && baseline.fields[field.key] === SOURCE_SECRET_MASK && !cleared[field.key]) problems[field.key] = 'Type the new value, or keep the old one.';
    else if (field.required) problems[field.key] = `${field.label} is needed.`;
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
  const labels: Record<string, string> = { id: 'ID', name: 'Name', timeout: 'Time limit', ...Object.fromEntries(kind.fields.map((field) => [field.key, field.label])) };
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

export function relativeAge(value?: string): string {
  if (!value) return 'never';
  const milliseconds = Date.now() - new Date(value).valueOf();
  if (!Number.isFinite(milliseconds) || milliseconds < 0) return 'just now';
  const seconds = Math.floor(milliseconds / 1000);
  if (seconds < 10) return 'just now';
  if (seconds < 60) return `${seconds} s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} h ago`;
  return `${Math.floor(hours / 24)} d ago`;
}

export const took = (ms: number) => ms >= 1000 ? `${(ms / 1000).toFixed(1).replace(/\.0$/, '')} s` : `${ms < 1 ? '<1' : ms} ms`;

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

export function plural(count: number, singular: string, pluralWord = `${singular}s`): string {
  return `${count} ${count === 1 ? singular : pluralWord}`;
}
