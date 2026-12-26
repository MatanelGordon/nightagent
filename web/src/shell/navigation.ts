import { words } from '../lib/words';

export const primaryNavigation = [
  { section: 'prompts', label: words.prompts, href: '#prompts', icon: 'prompts' },
  { section: 'runs', label: words.runs, href: '#runs', icon: 'runs' },
  { section: 'logs', label: words.activity, href: '#logs', icon: 'logs' },
  { section: 'schedules', label: words.schedules, href: '#schedules', icon: 'schedules' },
  { section: 'responses', label: words.reports, href: '#responses', icon: 'reports' }
] as const;

export const phoneNavigation = primaryNavigation.slice(0, 4);
