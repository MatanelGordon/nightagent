import { MODEL_SECRET_MASK } from '../../lib/models';

/** One line of the extra headers while they are typed. old: the name was saved, so it is shown and not typed. */
export type HeaderRow = { id: number; name: string; value: string; old: boolean };

export const extraKeys = ['extra_headers', 'extra_body'];
export const extraTypes = ['headers', 'json'];
export const credentialsAgain = 'Enter it again: the place it is sent to has changed.';

const refusedHeaders = new Set(['host', 'content-length', 'content-type', 'content-encoding', 'transfer-encoding', 'connection', 'keep-alive', 'accept-encoding', 'upgrade', 'http2-settings', 'te', 'trailer', 'expect']);
const refusedBody = new Set(['model', 'messages', 'stream', 'stream_options', 'response_format', 'n']);
const tokenName = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;

/** The rows of a draft value: a list stays as it is, the object of the service becomes one row for each name. */
export function headerRows(value: unknown): HeaderRow[] {
  if (Array.isArray(value)) return value as HeaderRow[];
  if (!value || typeof value !== 'object') return [];
  return Object.entries(value as Record<string, unknown>).map(([name, text], id) => ({ id, name, value: String(text ?? ''), old: text === MODEL_SECRET_MASK }));
}

/** What would be sent: name to value, wholly empty rows left out, in the order of the lowercase names. */
export function headersObject(value: unknown): Record<string, string> {
  const rows = headerRows(value).filter((row) => row.name.trim() !== '' || row.value !== '');
  return Object.fromEntries(rows.map((row) => [row.name.trim(), row.value]).sort(([left], [right]) => left.toLowerCase().localeCompare(right.toLowerCase()) || left.localeCompare(right)));
}

/** The body as it is sent: the text as typed, only trimmed. It is never parsed and written again. */
export const bodyText = (value: unknown): string => (typeof value === 'string' ? value : '').trim();

export function headerCount(value: unknown): number {
  return Object.keys(headersObject(value)).length;
}

/** The first thing wrong with the headers, as a short sentence without any value; '' when they are fine. */
export function headerProblem(value: unknown): string {
  const rows = headerRows(value);
  const seen = new Map<string, string>();
  let used = 0;
  for (const [index, row] of rows.entries()) {
    const name = row.name.trim();
    if (!name && row.value === '') continue;
    used++;
    if (!name) return `Give header ${index + 1} a name.`;
    if (name.length > 100 || !tokenName.test(name)) return `${name} is not a header name: use letters, digits and - _ . ! # $ % & ' * + ^ \` | ~, at most 100.`;
    const lower = name.toLowerCase();
    if (refusedHeaders.has(lower) || lower.startsWith('proxy-')) return `${name} is set by NightAgent and cannot be changed.`;
    if (seen.has(lower)) return `${name} is listed twice. Names are the same with or without capitals.`;
    seen.set(lower, name);
    if (row.value === '') return `Give ${name} a value, or remove it.`;
    if (row.value === MODEL_SECRET_MASK) continue;
    if (row.value.length > 8192) return `The value of ${name} is longer than 8192 characters.`;
    if (!/^[\t\x20-\x7e]*$/.test(row.value)) return `The value of ${name} may hold only printable ASCII characters.`;
    if (/^[ \t]|[ \t]$/.test(row.value)) return `The value of ${name} cannot start or end with a space.`;
  }
  return used > 32 ? 'At most 32 headers.' : '';
}

/** The first thing wrong with the body, in plain words; '' when it is fine or empty. */
export function bodyProblem(value: unknown): string {
  const text = bodyText(value);
  if (!text) return '';
  let parsed: unknown;
  try { parsed = JSON.parse(text); }
  catch (reason) { return `This is not valid JSON: ${(reason instanceof Error ? reason.message : String(reason)).replace(/\.\s*$/, '')}.`; }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return 'It must be one JSON object, between { and }.';
  const key = Object.keys(parsed).find((name) => refusedBody.has(name.toLowerCase()));
  return key ? `NightAgent needs ${key} for itself, so it cannot be in the extra body.` : '';
}

/** The summary of the Advanced disclosure: what is set. */
export function advancedSummary(headers: unknown, body: unknown): string {
  const count = headerCount(headers);
  const parts = [...(count ? [`${count} ${count === 1 ? 'header' : 'headers'}`] : []), ...(bodyText(body) ? ['extra body'] : [])];
  return parts.length ? `Advanced · ${parts.join(', ')}` : 'Advanced';
}

/** True when some header of the draft still holds the mask of a saved value. */
export const hasMaskedHeader = (value: unknown): boolean => headerRows(value).some((row) => row.value === MODEL_SECRET_MASK);
