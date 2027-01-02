import { bodyText, headersObject } from './model-extras';

type Field = { key: string; type: string; default: unknown };
type Draft = { kind: string; fields: Record<string, unknown> };
type KindList = { kinds: Array<{ name: string; fields: Field[] }> };

export const numericField = (field: Field) => field.type === 'number' || field.type === 'decimal';

export function normalizedField(field: Field, value: unknown): unknown {
  if (field.type === 'headers') return headersObject(value);
  if (field.type === 'json') return bodyText(value);
  if (!numericField(field)) return value;
  if (String(value ?? '').trim() === '') return field.default;
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : value;
}

export function submittedFields<T extends Draft>(draft: T, list: KindList): T {
  const fields = list.kinds.find((item) => item.name === draft.kind)?.fields ?? [];
  return {
    ...draft,
    fields: {
      ...draft.fields,
      ...Object.fromEntries(fields.filter((field) => numericField(field) || field.type === 'headers' || field.type === 'json').map((field) => [field.key, normalizedField(field, draft.fields[field.key])]))
    }
  };
}
