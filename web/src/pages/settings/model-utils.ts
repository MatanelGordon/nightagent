import { MODEL_SECRET_MASK, type Model, type ModelDraft, type ModelField, type ModelList, type ModelMove } from '../../lib/models';
import { normalizedField, numericField, submittedFields } from './field-utils';
import { bodyProblem, extraKeys, bodyText, headerProblem, headersObject } from './model-extras';

export const cloneModel = <T>(value: T): T => JSON.parse(JSON.stringify(value)) as T;
const same = (left: unknown, right: unknown) => JSON.stringify(left) === JSON.stringify(right);

export function submittedModel(draft: ModelDraft, list: ModelList): ModelDraft {
  return submittedFields(draft, list);
}

export function modelDraft(model: Model): ModelDraft {
  const { builtin: _builtin, environment: _environment, ...draft } = cloneModel(model);
  return draft;
}

export function newModelDraft(list: ModelList): ModelDraft {
  const kind = list.kinds[0];
  return { id: '', kind: kind?.name ?? '', name: '', uses: [], fields: Object.fromEntries((kind?.fields ?? []).map((field) => [field.key, cloneModel(field.default)])) };
}

export function modelConnectionKey(draft: ModelDraft): string {
  return JSON.stringify({ id: draft.id, kind: draft.kind, url: draft.fields.url, model: draft.fields.model, token: draft.fields.token, extra_headers: headersObject(draft.fields.extra_headers), extra_body: bodyText(draft.fields.extra_body) });
}

export function modelProblems(draft: ModelDraft, baseline: ModelDraft, list: ModelList, isNew: boolean, cleared: Record<string, boolean>): Record<string, string> {
  const problems: Record<string, string> = {};
  if (!draft.name.trim()) problems.name = 'Give this model a name.';
  if (isNew && !/^[a-z][a-z0-9-]{0,31}$/.test(draft.id)) problems.id = 'Start with a letter, then use lowercase letters, digits and hyphens, at most 32.';
  else if (isNew && list.items.some((item) => item.id === draft.id)) problems.id = 'A model with this ID already exists.';
  for (const field of list.kinds.find((item) => item.name === draft.kind)?.fields ?? []) {
    if (field.type === 'headers' || field.type === 'json') {
      const problem = field.type === 'headers' ? headerProblem(draft.fields[field.key]) : bodyProblem(draft.fields[field.key]);
      if (problem) problems[field.key] = problem;
      continue;
    }
    const value = String(draft.fields[field.key] ?? '').trim();
    if (numericField(field)) {
      if (!value && field.default === undefined) problems[field.key] = `${field.label} is needed.`;
      else if (value && !Number.isFinite(Number(value))) problems[field.key] = 'Enter a number.';
      continue;
    }
    if (value) continue;
    if (field.secret && baseline.fields[field.key] === MODEL_SECRET_MASK && !cleared[field.key]) problems[field.key] = 'Type the new value, or keep the old one.';
    else if (field.required) problems[field.key] = `${field.label} is needed.`;
  }
  return problems;
}

export function modelRefusedFields(message: string, draft: ModelDraft, fields: ModelField[]): Record<string, string> {
  const prefix = `models.${draft.id}.`;
  if (!message.startsWith(prefix)) return {};
  const [, key, rest] = /^([a-z_]+)(?:[.[][^\s:]*)?[\s:]+(.*)$/s.exec(message.slice(prefix.length)) ?? [];
  const labels = { id: 'ID', name: 'Name', ...Object.fromEntries(fields.map((field) => [field.key, field.label])) };
  const colon = extraKeys.includes(key) ? ':' : '';
  return key && labels[key as keyof typeof labels] ? { [key]: `${labels[key as keyof typeof labels]}${colon} ${rest}`.replace(/\.?$/, '.') } : {};
}

export function modelProblem(reason: unknown): string {
  return (reason instanceof Error ? reason.message : String(reason)).replace(/\.\s*$/, '');
}

export function modelID(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^[^a-z]+/, '').slice(0, 32).replace(/-+$/, '');
}

export function modelHost(value: unknown): string {
  try { return new URL(String(value)).host || String(value); }
  catch { return String(value || 'No URL'); }
}

export function usedFor(model: Pick<Model, 'uses'>, list: ModelList): string {
  return model.uses.length
    ? `Used for: ${model.uses.map((name) => list.uses.find((use) => use.name === name)?.label ?? name).join(', ')}`
    : 'Not used';
}

export function missingUse(use: ModelList['uses'][number]): { warning: string; effect: string } {
  const knownEffect = use.name === 'report' ? 'No reports are made.' : use.name === 'logs' ? 'Ask is off.' : use.name === 'settings' ? 'The assistant is off.' : use.name === 'mcp' ? 'AI sessions do not get night_ask.' : '';
  return {
    warning: `No model is used for ${use.label}.${knownEffect ? ` ${knownEffect}` : ''}`,
    effect: knownEffect || 'No model is used.'
  };
}

export function modelUseVariable(modelID: string, use: string, list: ModelList): string {
  const model = list.items.find((item) => item.id === modelID);
  return model?.environment.uses
    ?? list.items.find((item) => item.id !== modelID && item.uses.includes(use))?.environment.uses
    ?? '';
}

export function moveSentence(moves: ModelMove[], before: ModelList): string {
  if (!moves.length) return '';
  const parts = moves.map((move) => {
    const use = before.uses.find((item) => item.name === move.use)?.label ?? move.use;
    const from = before.items.find((item) => item.id === move.from)?.name ?? move.from;
    return `${use} from ${from}`;
  });
  return `Moves ${parts.join(' and ')}.`;
}

export function movedSentence(moves: ModelMove[], before: ModelList): string {
  return moveSentence(moves, before).replace(/^Moves /, 'Moved ');
}

export function plannedMoves(draft: ModelDraft, list: ModelList): ModelMove[] {
  return list.uses.flatMap((use) => draft.uses.includes(use.name)
    ? list.items.filter((item) => item.id !== draft.id && item.uses.includes(use.name)).map((item) => ({ use: use.name, from: item.id })) : []);
}

export const modelChanged = (left: ModelDraft, right: ModelDraft, list: ModelList): boolean =>
  !same(submittedModel(left, list), submittedModel(right, list));

export function mergeModelDraft(base: ModelDraft, typed: ModelDraft, live: Model, list: ModelList): ModelDraft {
  const fields = list.kinds.find((item) => item.name === live.kind)?.fields ?? [];
  const field = (key: string, value: unknown) => normalizedField(fields.find((item) => item.key === key) ?? { key, label: key, help: '', type: '', default: undefined }, value);
  const next = modelDraft(live);
  const value = (key: keyof ModelDraft) => live.environment[String(key)] || same(base[key], typed[key]) ? next[key] : typed[key];
  return {
    ...next,
    name: value('name') as string,
    uses: value('uses') as string[],
    fields: Object.fromEntries(Object.entries(next.fields).map(([key, now]) => [
      key,
      live.environment[key] || same(field(key, base.fields[key]), field(key, typed.fields[key])) ? now : typed.fields[key]
    ]))
  };
}

export function modelChangeNote(before: Model, after: Model, list: ModelList): string {
  const fields = [...new Set([before.kind, after.kind])].flatMap((name) => list.kinds.find((item) => item.name === name)?.fields ?? []);
  const labels = [
    ...([['name', 'Name'], ['kind', 'Kind'], ['uses', 'Used for']] as const)
      .filter(([key]) => !same(before[key], after[key])).map(([, label]) => label),
    ...fields.filter((field) => !same(normalizedField(field, before.fields[field.key]), normalizedField(field, after.fields[field.key]))).map((field) => field.label)
  ];
  if (!labels.length) return `${after.name} itself is as before.`;
  return `${before.name} is now ${after.name}. Different: ${[...new Set(labels)].join(', ')}.`;
}

export function modelDeleteVariable(model: Model): string {
  const keys = model.builtin ? ['url', 'model', 'token', 'extra_headers', 'extra_body'] : Object.keys(model.environment);
  return keys.map((key) => model.environment[key]).find(Boolean) ?? '';
}

const lost: Record<string, string> = { report: 'reports stop', logs: 'Ask turns off', settings: 'the Settings assistant turns off', mcp: 'AI sessions lose night_ask' };
/** What stops when the model with these uses goes, as the begin of a sentence. */
export function lostUses(uses: string[]) {
  const parts = uses.map((use) => lost[use] ?? `${use} stops`);
  const text = parts.length > 1 ? `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}` : parts[0] ?? '';
  return text.charAt(0).toUpperCase() + text.slice(1);
}
