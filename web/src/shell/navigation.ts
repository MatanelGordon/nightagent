import type { Route } from '../lib/router';
import { words } from '../lib/words';

export const primaryNavigation = [
  { section: 'prompts', label: words.prompts, href: '#prompts', icon: 'prompts' },
  { section: 'runs', label: words.runs, href: '#runs', icon: 'runs' },
  { section: 'logs', label: words.activity, href: '#activity', icon: 'logs' },
  { section: 'schedules', label: words.schedules, href: '#schedules', icon: 'schedules' }
] as const;

// The pages at the foot of the desktop rail, which the phone's bottom bar has no room for: its More opens them.
export const moreNavigation = [
  { section: 'settings', label: words.settings, href: '#settings', icon: 'settings' }
] as const;

export type PageAction = { label: string; href: string };

// The main button of a list page, named by the address alone: it is there with the first paint, and it does not
// move when the page's data arrives. Add a prompt has the page to itself, so it has none there.
export function pageAction(route: Route): PageAction | null {
  if (route.id === 'prompts' && route.params.tab !== 'add') return { label: 'Add a prompt', href: '#prompts/add' };
  if (route.id === 'schedules') return { label: 'New schedule', href: '#schedules/new' };
  return null;
}
