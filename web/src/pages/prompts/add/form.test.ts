import { describe, expect, it } from 'vitest';
import { deviceChoice, immediateInput, queueInput, runChoice, type PromptOrigin, type RunChoice } from './form';
import { nextNight, noDays } from './test-fixtures';

const choice = (origin: PromptOrigin) => ({
  origin, run: 'old-run', steps: ['one.md', 'two.md'], edited: false, content: '# Kept',
  name: origin === 'waiting' ? 'renamed.md' : 'one.md', file: 'one.md', source: 'team',
  uploadContent: '# Device', newChain: true, after: ['tail']
});

describe('when it runs', () => {
  it.each<[RunChoice | '', RunChoice | '', RunChoice | '']>([
    ['', 'schedule', ''],
    ['schedule', 'schedule', ''],
    ['immediate', 'immediate', 'immediate'],
    ['draft', 'draft', 'draft']
  ])('counts the choice "%s" as "%s", and as "%s" without a next run', (chosen, withNext, without) => {
    expect(runChoice(chosen, nextNight, false)).toBe(withNext);
    expect(runChoice(chosen, noDays, false)).toBe(without);
  });

  it('never keeps a file as a draft that a start takes by its name', () => {
    expect(runChoice('draft', nextNight, true)).toBe('');
  });
});

describe('add prompt form inputs', () => {
  it.each<PromptOrigin>(['upload', 'waiting', 'history', 'history_steps'])(
    'uses the same %s origin for a direct run and a queued run',
    (origin) => {
      const direct = immediateInput(choice(origin));
      const queued = queueInput(choice(origin));
      expect(queued).toEqual({ ...direct, new_chain: true });
      expect(direct).not.toHaveProperty('new_chain');
      expect(direct).not.toHaveProperty('after');
    }
  );

  it('derives the device preview from accepted name and text', () => {
    expect(deviceChoice('plan.md', '---\nmodel: fast\n---\n\n## Review the plan\nDetails')).toEqual({
      name: 'plan.md', bytes: 47, title: 'Review the plan'
    });
    expect(deviceChoice('bom.md', '\uFEFF# Visible title')).toMatchObject({ title: 'Visible title' });
    expect(deviceChoice('broken.md', '---\nmodel: fast\n# Not a body')).toMatchObject({ title: '' });
    expect(deviceChoice('', '# Missing')).toBeNull();
  });
});
