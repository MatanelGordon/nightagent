// What a person picks in the project picker, and the words about it. The picker is in Add a prompt, where the
// choice is sent beside the text, and in the schedule editor, where it is written into the text.
import type { KeyValue } from '../../../lib/queue/front-matter';
import type { ProjectChoice } from '../../../lib/queue/types';
import { plural } from '../../../lib/format';
import type { Project } from '../../projects/api';

// What decides while nothing is picked. id: '' is no project, and null is not known, because the text was not read
// or its key is unclear. from: whose word it is, the text of the prompt or the run that it ran in before.
export type Own = { id: string | null; from: 'prompt' | 'run' };

export const ownOf = (key: KeyValue): Own => ({ id: key.state === 'missing' ? '' : key.state === 'set' ? key.value : null, from: 'prompt' });

// The project that the prompt works in: its ID, '' for none, or null when that is not known.
export const worksIn = (choice: ProjectChoice | undefined, own: Own): string | null =>
  !choice || choice.use === 'prompt' ? own.id : choice.use === 'none' ? '' : choice.id;

// What can be picked: a project that is being made or was not made cannot run a prompt.
export const usable = (projects: Project[]) => projects.filter((project) => project.state === 'active');

export function ownWords(own: Own, projects: Project[]): string {
  const start = own.from === 'run' ? 'As in that run' : 'As the prompt says';
  if (own.id === null) return start;
  return `${start}: ${own.id ? projects.find((project) => project.id === own.id)?.name ?? own.id : 'no project'}`;
}

const folderProblems: Record<string, string> = {
  missing: 'The folder is missing now.', unreadable: 'NightAgent cannot open the folder now.', replaced: 'Another folder is in its place now.'
};
// folderProblem is what is wrong with the folder now, or ''. It may be right again when the prompt starts.
export const folderProblem = (project: Project) => folderProblems[project.status.folder] ?? '';

// defaultsWords names the defaults that the project gives to its prompts, or ''.
export function defaultsWords({ defaults }: Project): string {
  const parts = [
    defaults.model && `model ${defaults.model}`, defaults.timeout && `time limit ${defaults.timeout}`,
    defaults.max_retries !== null && plural(defaults.max_retries, 'retry', 'retries'), defaults.extra_args.length > 0 && 'extra flags'
  ].filter(Boolean);
  return parts.length ? `Its defaults: ${parts.join(', ')}.` : '';
}
