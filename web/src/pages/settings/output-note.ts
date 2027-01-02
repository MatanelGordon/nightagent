import { READ_TIMEOUT, requestResponse } from '../../lib/api';

export type OutputNote = {
  text: string;
  default_text: string;
  is_default: boolean;
  path: string;
  editable: boolean;
  problem: string;
  output_dir: string;
};
export type NoteAnswer = { note: OutputNote; etag: string };

export const NOTE_LIMIT = 4096;
export const FOLDER_MARK = '{output_dir}';
const unreadable = 'NightAgent returned an answer the page could not read. Try again.';

// The client shortens the message of a refused request that has a body, so the service's own words are read here.
export class NoteError extends Error {
  constructor(message: string, readonly code = '', readonly status = 0) { super(message); }
}

export const bytesOf = (text: string) => new TextEncoder().encode(text).length;
// split and join, so that a folder such as /a/$&/b is put in as it is.
export const fillIn = (text: string, folder: string) => text.split(FOLDER_MARK).join(folder);

export const EXAMPLE_ID = 'k7m2x4q5w3hn6tbd';
// The folder with the example name of an own folder, with one slash between them.
export const ownFolder = (folder: string) => `${folder.replace(/\/+$/, '')}/${EXAMPLE_ID}`;

// Why the text cannot be saved, or an empty string.
export function textProblem(text: string): string {
  if (text.includes('\0')) return 'The text cannot contain a NUL character.';
  if (bytesOf(text) > NOTE_LIMIT) return `The text is over ${NOTE_LIMIT.toLocaleString('en-US')} bytes. Shorten it.`;
  if (!text.includes(FOLDER_MARK)) return `The text must contain ${FOLDER_MARK}, which stands for the folder.`;
  return '';
}

function readNote(body: unknown): OutputNote {
  const note = body as Partial<OutputNote> | null;
  if (!note || typeof note.text !== 'string' || typeof note.default_text !== 'string' || typeof note.editable !== 'boolean') throw new Error(unreadable);
  return {
    text: note.text, default_text: note.default_text, is_default: note.is_default === true, path: String(note.path ?? ''),
    editable: note.editable, problem: String(note.problem ?? ''), output_dir: String(note.output_dir ?? '')
  };
}

async function refusal(response: Response): Promise<NoteError> {
  const body = await response.json().catch(() => null) as { code?: string; message?: string; error?: string } | null;
  return new NoteError(body?.message || body?.error || `${response.status} ${response.statusText}`.trim(), body?.code ?? '', response.status);
}

async function call(method: string, body?: unknown, etag?: string): Promise<NoteAnswer> {
  const headers = new Headers();
  if (method !== 'GET') headers.set('Content-Type', 'application/json');
  if (etag) headers.set('If-Match', etag);
  const response = await requestResponse('output-note', { method, headers, timeout: READ_TIMEOUT, body: body === undefined ? undefined : JSON.stringify(body) });
  if (!response.ok) throw await refusal(response);
  const note = readNote(await response.json().catch(() => { throw new Error(unreadable); }));
  return { note, etag: response.headers.get('ETag') ?? '' };
}

export const getNote = () => call('GET');
export const saveNote = (text: string, etag: string) => call('PUT', { text }, etag);
export const resetNote = (etag: string) => call('DELETE', {}, etag);

export const problemOf = (reason: unknown) => (reason instanceof Error ? reason.message : String(reason)).replace(/\.\s*$/, '');
