import { MODEL_SECRET_MASK, type Model, type ModelDraft, type ModelField, type ModelList, type ModelMove } from '../../lib/models';

export const cloneModel = <T>(value: T): T => JSON.parse(JSON.stringify(value)) as T;
const same = (left: unknown, right: unknown) => JSON.stringify(left) === JSON.stringify(right);

export function modelDraft(model: Model): ModelDraft {
  const { builtin: _builtin, environment: _environment, ...draft } = cloneModel(model);
  return draft;
}

export function newModelDraft(list: ModelList): ModelDraft {
  const kind = list.kinds[0];
  return { id: '', kind: kind?.name ?? '', name: '', uses: [], fields: Object.fromEntries((kind?.fields ?? []).map((field) => [field.key, cloneModel(field.default)])) };
}

export function modelConnectionKey(draft: ModelDraft): string {
  return JSON.stringify({ id: draft.id, kind: draft.kind, url: draft.fields.url, model: draft.fields.model, token: draft.fields.token });
}

export function modelProblems(draft: ModelDraft, baseline: ModelDraft, list: ModelList, isNew: boolean, cleared: Record<string, boolean>): Record<string, string> {
  const problems: Record<string, string> = {};
  if (!draft.name.trim()) problems.name = 'Give this model a name.';
  if (isNew && !/^[a-z][a-z0-9-]{0,31}$/.test(draft.id)) problems.id = 'Start with a letter, then use lowercase letters, digits and hyphens, at most 32.';
  else if (isNew && list.items.some((item) => item.id === draft.id)) problems.id = 'A model with this ID already exists.';
  for (const field of list.kinds.find((item) => item.name === draft.kind)?.fields ?? []) {
    const value = String(draft.fields[field.key] ?? '').trim();
    if (value) continue;
    if (field.secret && baseline.fields[field.key] === MODEL_SECRET_MASK && !cleared[field.key]) problems[field.key] = 'Type the new value, or keep the old one.';
    else if (field.required) problems[field.key] = `${field.label} is needed.`;
  }
  return problems;
}

export function modelRefusedFields(message: string, draft: ModelDraft, fields: ModelField[]): Record<string, string> {
  const prefix = `models.${draft.id}.`;
  if (!message.startsWith(prefix)) return {};
  const [, key, rest] = /^([a-z_]+)[\s:]+(.*)$/s.exec(message.slice(prefix.length)) ?? [];
  const labels = { id: 'ID', name: 'Name', ...Object.fromEntries(fields.map((field) => [field.key, field.label])) };
  return key && labels[key as keyof typeof labels] ? { [key]: `${labels[key as keyof typeof labels]} ${rest}`.replace(/\.?$/, '.') } : {};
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

export function moveSentence(moves: ModelMove[], before: ModelList): string {
  if (!moves.length) return '';
  const parts = moves.map((move) => {
    const use = before.uses.find((item) => item.name === move.use)?.label ?? move.use;
    const from = before.items.find((item) => item.id === move.from)?.name ?? move.from;
    return `${use} from ${from}`;
  });
  return `Moves ${parts.join(' and ')}.`;
}

export function plannedMoves(draft: ModelDraft, list: ModelList): ModelMove[] {
  return list.uses.flatMap((use) => draft.uses.includes(use.name)
    ? list.items.filter((item) => item.id !== draft.id && item.uses.includes(use.name)).map((item) => ({ use: use.name, from: item.id })) : []);
}

export const modelChanged = (left: ModelDraft, right: ModelDraft): boolean => !same(left, right);
