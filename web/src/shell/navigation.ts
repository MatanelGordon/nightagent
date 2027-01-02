import { words } from '../lib/words';

export const primaryNavigation = [
  { section: 'prompts', label: words.prompts, href: '#prompts', icon: 'prompts' },
  { section: 'runs', label: words.runs, href: '#runs', icon: 'runs' },
  { section: 'logs', label: words.activity, href: '#activity', icon: 'logs' },
  { section: 'schedules', label: words.schedules, href: '#schedules', icon: 'schedules' }
] as const;

// The pages at the foot of the desktop rail, which the phone's bottom bar has no room for: its More opens them.
export const moreNavigation = [
  { section: 'projects', label: words.projects, href: '#projects', icon: 'folder' },
  { section: 'settings', label: words.settings, href: '#settings', icon: 'settings' }
] as const;
