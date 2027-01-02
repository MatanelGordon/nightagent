import type { StepProject } from '../../lib/timeline/run-data';

export type ProjectLabel = { name: string; others: string; title: string };

const shownName = (project: StepProject) => project.name || project.id;

// The records of the steps that have one.
export const projectsOf = (steps: { project?: StepProject }[]): StepProject[] => steps.flatMap((step) => step.project ? [step.project] : []);

// What the chip says for the projects of one or more steps: each ID counts once, the first name shows, the others are counted.
// title has all the names, or the whole name and the path of a single project.
export function projectLabel(projects: StepProject[]): ProjectLabel | null {
  const once = new Map<string, StepProject>();
  projects.forEach((project) => { if (!once.has(project.id)) once.set(project.id, project); });
  const all = [...once.values()];
  if (!all.length) return null;
  const others = all.length > 1 ? ` +${all.length - 1}` : '';
  const title = all.length === 1 ? [shownName(all[0]), all[0].path].filter(Boolean).join(' · ') : all.map(shownName).join(', ');
  return { name: shownName(all[0]), others, title };
}
