import { describe, expect, it } from 'vitest';
import type { WaitingItem } from '../../../lib/queue';
import { deviceChoice, draftProblem, immediateInput, queueInput, type PromptOrigin } from './form';

const choice = (origin: PromptOrigin) => ({
  origin, run: 'old-run', steps: ['one.md', 'two.md'], edited: false, content: '# Kept',
  name: origin === 'waiting' ? 'renamed.md' : 'one.md', file: 'one.md', source: 'team',
  uploadContent: '# Device', after: [] as string[]
});
const file = { name: 'next.md', bytes: 1, modified: '', title: '', issue: '' };

describe('keeping a waiting file as a draft', () => {
  it.each([
    ['a draft', { queued: false, runs: false }, ''],
    ['a file with a copy in the queue', { queued: true, runs: false }, 'A copy is already in the queue. Remove it from the queue first.'],
    ['a file that a start would skip', { queued: false, runs: false, blocked: true }, 'The name fits, but a start would skip this file for now.'],
    ['a file that runs by its name', { queued: false, runs: true }, 'Prompts here run by their names, so a start takes it anyway.'],
    ['a file the service said nothing more about', { queued: false }, 'Draft status is unknown. Check Drafts and try again.']
  ] satisfies [string, Pick<WaitingItem, 'queued' | 'runs' | 'blocked'>, string][])('says why it cannot be done for %s', (_name, state, reason) => {
    expect(draftProblem({ ...file, ...state })).toBe(reason);
  });

  it('does not know before the file was listed', () => {
    expect(draftProblem(undefined)).toBe('Draft status is unknown. Check Drafts and try again.');
  });
});

describe('add prompt form inputs', () => {
  it.each<PromptOrigin>(['upload', 'waiting', 'history', 'history_steps'])(
    'uses the same %s origin for a run of its own and for the queue',
    (origin) => {
      const direct = immediateInput(choice(origin));
      const added = queueInput(choice(origin));
      expect(added).toEqual({ ...direct, new_chain: true });
      expect(direct).not.toHaveProperty('new_chain');
      expect(direct).not.toHaveProperty('after');
    }
  );

  it('lets the picks decide between a chain of its own and a wait', () => {
    const step = { run: 'old-run', step: 'last.md' };
    expect(queueInput({ ...choice('upload'), after: ['tail'] })).toEqual({ name: 'one.md', content: '# Device', after: ['tail'] });
    expect(queueInput({ ...choice('upload'), afterSteps: [step] })).toEqual({ name: 'one.md', content: '# Device', after: [], after_steps: [step] });
    expect(queueInput({ ...choice('upload'), afterSteps: [] })).toEqual({ name: 'one.md', content: '# Device', new_chain: true });
  });

  it('sends requires_success only when it was chosen, on or off, and the prompt waits for something', () => {
    expect(queueInput({ ...choice('upload'), after: ['tail'], requiresSuccess: true })).toEqual({ name: 'one.md', content: '# Device', after: ['tail'], requires_success: true });
    // Off is a choice too: it wins over a front matter that says true.
    expect(queueInput({ ...choice('upload'), after: ['tail'], requiresSuccess: false })).toEqual({ name: 'one.md', content: '# Device', after: ['tail'], requires_success: false });
    expect(queueInput({ ...choice('upload'), after: ['tail'] })).not.toHaveProperty('requires_success');
    expect(queueInput({ ...choice('upload'), requiresSuccess: true })).toEqual({ name: 'one.md', content: '# Device', new_chain: true });
  });

  it('derives the device preview from accepted name and text', () => {
    expect(deviceChoice('plan.md', '---\nmodel: fast\n---\n\n## Review the plan\nDetails')).toEqual({
      name: 'plan.md', bytes: 47, title: 'Review the plan'
    });
    expect(deviceChoice('bom.md', '\uFEFF# Visible title')).toMatchObject({ title: 'Visible title' });
    expect(deviceChoice('broken.md', '---\nmodel: fast\n# Not a body')).toMatchObject({ title: '' });
    expect(deviceChoice('', '# Missing')).toBeNull();
  });
});
