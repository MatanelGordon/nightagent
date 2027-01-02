import type { Route } from './index';
import { words } from '../words';

// The browser title of a route. A page of one run names it, and a page of one step names the step before it, so a
// tab, a bookmark and the history tell two steps apart.
export function browserTitle(route: Route): string {
  const { run, step, project } = route.params;
  const of = route.id === 'report' || route.id === 'page' ? [step, route.title, run, words.runs]
    : route.id === 'step' ? [step, run, words.runs]
    : route.id === 'run' || route.id === 'night' ? [run, words.runs]
    : route.id === 'project' ? [project, words.settings]
    : [route.title];
  return [...of, 'NightAgent'].join(' · ');
}
