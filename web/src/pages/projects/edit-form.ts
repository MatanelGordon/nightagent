import type { Project, ProjectChange } from './api';
import { daysAreValid, daysWords } from './project-form';

// The sentences of the three ways a project is asked about a prompt. The page and the sheet say the same.
export const TIERS: Array<{ id: string; label: string; text: string }> = [
  { id: 'strict', label: 'Strict', text: 'Ask about everything that is not certain.' },
  { id: 'normal', label: 'Normal', text: 'Ask about what changes the result.' },
  { id: 'loose', label: 'Loose', text: 'Ask only about what cannot be undone.' }
];
export const tierOf = (id: string) => TIERS.find((tier) => tier.id === id);
export const decisionsNote = 'It changes nothing in a run.';

// How a project came to be.
export const KINDS: Record<string, string> = { folder: 'Existing folder', empty: 'New empty folder', clone: 'Cloned from git, once' };

export type ContextKind = 'none' | 'folder' | 'managed';
// What the sheet edits. Every field is text, as it stands in its input.
export type Draft = {
  path: string; name: string; description: string; decisions: string;
  contextKind: ContextKind; contextPath: string;
  model: string; timeout: string; retries: string; flags: string; one: boolean;
  temporary: boolean; days: string;
};
// A field that is kept or merged on its own, in the order of the sheet.
export type Key = 'path' | 'name' | 'description' | 'decisions' | 'context' | 'model' | 'timeout' | 'retries' | 'flags' | 'one' | 'temporary';
export const keys: Key[] = ['path', 'name', 'description', 'decisions', 'context', 'model', 'timeout', 'retries', 'flags', 'one', 'temporary'];
export const labels: Record<Key, string> = {
  path: 'Folder', name: 'Name', description: 'Description', decisions: 'Decisions', context: 'Context folder',
  model: 'Model', timeout: 'Time limit', retries: 'Retries', flags: 'Extra flags', one: 'One prompt at a time', temporary: 'Temporary'
};
export type Problems = Partial<Record<Key, string>>;

export function draftOf(project: Project): Draft {
  const context = project.context;
  return {
    path: project.path, name: project.name, description: project.description, decisions: project.decisions,
    contextKind: context === '' ? 'none' : context === 'managed' ? 'managed' : 'folder', contextPath: context === 'managed' ? '' : context,
    model: project.defaults.model, timeout: project.defaults.timeout, retries: project.defaults.max_retries === null ? '' : String(project.defaults.max_retries),
    flags: project.defaults.extra_args.join('\n'), one: project.one_at_a_time,
    temporary: project.temporary !== null, days: project.temporary ? String(project.temporary.days) : ''
  };
}

const contextOf = (draft: Draft) => draft.contextKind === 'none' ? '' : draft.contextKind === 'managed' ? 'managed' : draft.contextPath;

// The value of a field, for comparing. The path of a context that is not a folder says nothing, and a folder
// that is still to be named is not the same as none. Days that are not on say nothing.
function valueOf(draft: Draft, key: Key): string | boolean {
  if (key === 'context') return draft.contextKind === 'folder' ? `folder ${draft.contextPath}` : draft.contextKind;
  if (key === 'temporary') return draft.temporary ? `on ${draft.days.trim()}` : 'off';
  return draft[key];
}

export const changedKeys = (base: Draft, draft: Draft): Key[] => keys.filter((key) => valueOf(base, key) !== valueOf(draft, key));

function take(draft: Draft, from: Draft, key: Key): Draft {
  if (key === 'context') return { ...draft, contextKind: from.contextKind, contextPath: from.contextPath };
  if (key === 'temporary') return { ...draft, temporary: from.temporary, days: from.days };
  return { ...draft, [key]: from[key] };
}

// A field that was not touched since base takes the value that is stored now; a touched one keeps what was typed.
export function merge(base: Draft, typed: Draft, now: Draft): { draft: Draft; theirs: Key[]; both: Key[] } {
  const mine = changedKeys(base, typed);
  const theirs = changedKeys(base, now);
  const draft = keys.reduce((next, key) => take(next, mine.includes(key) ? typed : now, key), typed);
  return { draft, theirs, both: theirs.filter((key) => mine.includes(key) && valueOf(typed, key) !== valueOf(now, key)) };
}

const lines = (text: string) => text.split(/\r?\n/).filter((line) => line !== '');

// A temporary project that was not changed goes back as it is stored; leaving it out makes the project not temporary.
function temporaryOf(stored: Project, draft: Draft, changed: boolean): Pick<ProjectChange, 'temporary'> {
  if (!changed) return stored.temporary ? { temporary: stored.temporary } : {};
  return draft.temporary ? { temporary: { days: Number(draft.days.trim()) } } : {};
}

// The body of PUT. What was not changed goes back exactly as it is stored, and what was changed is trimmed, except the flags.
export function putBody(stored: Project, base: Draft, draft: Draft): ProjectChange {
  const changed = changedKeys(base, draft);
  const text = (key: 'path' | 'name' | 'description' | 'model' | 'timeout', was: string) => changed.includes(key) ? draft[key].trim() : was;
  const retries = changed.includes('retries') ? (draft.retries.trim() === '' ? null : Number(draft.retries.trim())) : stored.defaults.max_retries;
  return {
    name: text('name', stored.name),
    path: text('path', stored.path),
    description: text('description', stored.description),
    context: changed.includes('context') ? contextOf(draft).trim() : stored.context,
    decisions: changed.includes('decisions') ? draft.decisions : stored.decisions,
    defaults: {
      model: text('model', stored.defaults.model),
      timeout: text('timeout', stored.defaults.timeout),
      ...(retries === null ? {} : { max_retries: retries }),
      extra_args: changed.includes('flags') ? lines(draft.flags) : stored.defaults.extra_args
    },
    one_at_a_time: changed.includes('one') ? draft.one : stored.one_at_a_time,
    ...temporaryOf(stored, draft, changed.includes('temporary'))
  };
}

// What is wrong before anything is sent. Only a field that was changed is looked at.
export function problems(base: Draft, draft: Draft): Problems {
  const changed = changedKeys(base, draft);
  const found: Problems = {};
  if (changed.includes('path') && !draft.path.trim().startsWith('/')) found.path = 'Use a full path that starts with /.';
  if (changed.includes('name') && !draft.name.trim()) found.name = 'Give it a name.';
  if (changed.includes('context') && draft.contextKind === 'folder' && !draft.contextPath.trim()) found.context = 'Name a folder in the project, or a full path.';
  if (changed.includes('retries') && draft.retries.trim() !== '' && !/^\d+$/.test(draft.retries.trim())) found.retries = 'A whole number.';
  if (changed.includes('temporary') && draft.temporary && !daysAreValid(draft.days)) found.temporary = daysWords;
  return found;
}

// The names the service gives to properties, and the field of the sheet each one belongs to.
const serverKeys: Record<string, Key> = {
  name: 'name', path: 'path', description: 'description', context: 'context', decisions: 'decisions',
  'defaults.model': 'model', 'defaults.timeout': 'timeout', 'defaults.max_retries': 'retries', 'defaults.extra_args': 'flags',
  temporary: 'temporary', 'temporary.days': 'temporary'
};
export function fieldsOf(fields: Record<string, string>): Problems {
  const found: Problems = {};
  for (const [name, text] of Object.entries(fields)) if (serverKeys[name]) found[serverKeys[name]] = text;
  return found;
}

export const listOf = (found: Key[]) => found.map((key) => labels[key]).join(', ');
