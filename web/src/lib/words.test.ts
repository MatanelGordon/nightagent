import { describe, expect, it } from 'vitest';
import { parseHash } from './router';
import { primaryNavigation } from '../shell/navigation';
import { words } from './words';

describe('glossary', () => {
  it('uses a single distinct label per concept', () => {
    expect(new Set(Object.values(words)).size).toBe(Object.keys(words).length);
    expect(words).toMatchObject({
      prompt: 'Prompt', drafts: 'Drafts', queue: 'Queue', run: 'Run', step: 'Step',
      chain: 'Chain', answer: 'Answer', report: 'Report', runSummary: 'Run summary',
      outputLog: 'Output log', activity: 'Activity', usageLimitWait: 'Usage-limit wait',
      schedule: 'Schedule', byRun: 'By run', byPrompt: 'By prompt'
    });
  });

  it('keeps the replaced words out of the navigation and the page titles', () => {
    const titles = ['', '#runs', '#run/r', '#step/r/s', '#report/r/s', '#page/r/s', '#raw/r/s', '#night/r', '#responses', '#prompts/history', '#runs/prompts',
      '#schedules', '#schedules/new', '#schedules/s', '#schedules/s/edit', '#settings', '#settings/projects', '#activity', '#activity/run/r', '#activity/step/r/s'].map(hash => parseHash(hash).title);
    for (const shown of [...titles, ...primaryNavigation.map(item => item.label)]) {
      expect(shown).not.toMatch(/night|raw output|results|response|waiting|inbox|^logs?$|recurring/i);
    }
    // One entry for what ran: Runs. Reports and History are views of it.
    expect(primaryNavigation.map(item => item.label)).toEqual([words.prompts, words.runs, words.activity, words.schedules]);
    expect(parseHash('#raw/r/s').title).toBe(words.step);
    expect(parseHash('#night/r').title).toBe(words.runSummary);
  });
});
