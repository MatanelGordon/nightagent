// The five moons and the page each of them opens. The labels are the Moon names; the classic UI keeps its own.
// route: the key of the page in the `pages` map of App.svelte. hash: where the moon leads, as the router writes it.
import type { MoonPage } from './contracts';

export const allMoons: MoonPage[] = [
  {
    id: 'runs', label: 'Runs', icon: 'start', stone: 'ice', ring: 0, hash: '#prompts', route: 'prompts',
    tabs: [{ id: 'queue', label: 'Queue', hash: '#prompts' }, { id: 'drafts', label: 'Drafts', hash: '#prompts/waiting' }]
  },
  {
    id: 'history', label: 'History', icon: 'past', stone: 'moss', ring: 1, hash: '#runs', route: 'runs',
    tabs: [{ id: 'runs', label: 'Runs', hash: '#runs' }, { id: 'reports', label: 'Reports', hash: '#reports' }]
  },
  { id: 'schedules', label: 'Schedules', icon: 'schedules', stone: 'sand', ring: 0, hash: '#schedules', route: 'schedules', tabs: [] },
  // The route of Logs is `logs` in the map, while its address is #activity.
  { id: 'logs', label: 'Logs', icon: 'logs', stone: 'ember', ring: 1, hash: '#activity', route: 'logs', tabs: [] },
  { id: 'projects', label: 'Projects', icon: 'projects', stone: 'amethyst', ring: 0, hash: '#projects', route: 'projects', tabs: [] }
];

// The moons whose page exists in this app: four now, five when a `projects` loader is added to the map.
export const moonsFor = (pages: Record<string, unknown>): MoonPage[] => allMoons.filter((entry) => Object.hasOwn(pages, entry.route));
