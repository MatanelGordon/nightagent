export const primaryNavigation = [
  { section: 'prompts', label: 'Prompts', href: '#prompts', icon: 'prompts' },
  { section: 'runs', label: 'Runs', href: '#runs', icon: 'runs' },
  { section: 'logs', label: 'Logs', href: '#logs', icon: 'logs' },
  { section: 'schedules', label: 'Schedules', href: '#schedules', icon: 'schedules' },
  { section: 'responses', label: 'Reports', href: '#responses', icon: 'reports' }
] as const;

export const phoneNavigation = primaryNavigation.slice(0, 4);
