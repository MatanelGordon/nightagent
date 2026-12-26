import { describe, expect, it } from 'vitest';
import { words } from './words';

describe('glossary', () => {
  it('uses a single distinct label per concept', () => {
    expect(new Set(Object.values(words)).size).toBe(Object.keys(words).length);
    expect(words).toMatchObject({
      prompt: 'Prompt', drafts: 'Drafts', queue: 'Queue', run: 'Run', step: 'Step',
      chain: 'Chain', answer: 'Answer', report: 'Report', runSummary: 'Run summary',
      outputLog: 'Output log', activity: 'Activity', usageLimitWait: 'Usage-limit wait',
      schedule: 'Schedule', byPrompt: 'By prompt'
    });
  });
});
