import { describe, expect, it } from 'vitest';
import * as app from '../App.svelte';
import { allMoons, moonsFor } from './registry';

const { pages } = app as unknown as { pages: Record<string, unknown> };
const fake = (...names: string[]) => Object.fromEntries(names.map((name) => [name, () => Promise.resolve({})]));

describe('the registry of moons', () => {
  it('has the five moons in the order and with the looks of the prototype', () => {
    expect(allMoons.map((moon) => [moon.id, moon.label, moon.icon, moon.stone, moon.ring])).toEqual([
      ['runs', 'Runs', 'start', 'ice', 0], ['history', 'History', 'past', 'moss', 1], ['schedules', 'Schedules', 'schedules', 'sand', 0],
      ['logs', 'Logs', 'logs', 'ember', 1], ['projects', 'Projects', 'projects', 'amethyst', 0]
    ]);
  });

  it('leads to the hashes of the router, tabs included', () => {
    expect(allMoons.map((moon) => [moon.hash, moon.route])).toEqual([['#prompts', 'prompts'], ['#runs', 'runs'], ['#schedules', 'schedules'], ['#activity', 'logs'], ['#projects', 'projects']]);
    expect(allMoons[0].tabs).toEqual([{ id: 'queue', label: 'Queue', hash: '#prompts' }, { id: 'drafts', label: 'Drafts', hash: '#prompts/waiting' }]);
    expect(allMoons[1].tabs).toEqual([{ id: 'runs', label: 'Runs', hash: '#runs' }, { id: 'reports', label: 'Reports', hash: '#reports' }]);
    expect(allMoons.slice(2).every((moon) => moon.tabs.length === 0)).toBe(true);
  });

  it('shows four moons on this base and five when a projects loader exists', () => {
    expect(moonsFor(pages).map((moon) => moon.id)).toEqual(['runs', 'history', 'schedules', 'logs']);
    expect(moonsFor(fake('prompts', 'runs', 'schedules', 'logs')).length).toBe(4);
    expect(moonsFor({ ...pages, projects: () => Promise.resolve({}) }).map((moon) => moon.id)).toEqual(['runs', 'history', 'schedules', 'logs', 'projects']);
    expect(moonsFor({})).toEqual([]);
  });

  it('checks the routes against the real pages, and every hash opens its own route', async () => {
    const { parseHash } = await import('../lib/router');
    for (const moon of allMoons.filter((entry) => entry.id !== 'projects')) {
      expect(Object.hasOwn(pages, moon.route), moon.id).toBe(true);
      expect(parseHash(moon.hash).id, moon.hash).toBe(moon.route);
      for (const tab of moon.tabs.filter((entry) => entry.hash !== '#reports')) expect(parseHash(tab.hash).id, tab.hash).toBe(moon.route);
    }
  });

  it('does not take a name that is only on the prototype of an object', () => {
    expect(moonsFor(Object.create({ prompts: () => null }))).toEqual([]);
  });
});
