import { describe, expect, it } from 'vitest';
import type { WaitingItem } from '../../../lib/queue';
import type { HistoryDetail } from '../../runs/prompts/api';
import { deviceChoice, draftProblem, immediateInput, knownText, namesOutputDir, ownProject, queueInput, type PromptOrigin } from './form';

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

describe('the project beside a prompt', () => {
  const pick = { use: 'project', id: 'shop' } as const;

  it.each<PromptOrigin>(['upload', 'write', 'waiting', 'history', 'history_steps'])('sends the choice for %s, in both forms', (origin) => {
    const queued = queueInput({ ...choice(origin), project: pick });
    const direct = immediateInput({ ...choice(origin), project: pick });
    expect(queued).toMatchObject({ project: pick, new_chain: true });
    expect(direct).toMatchObject({ project: pick });
    expect(direct).not.toHaveProperty('new_chain');
  });

  it.each<PromptOrigin>(['upload', 'waiting', 'history', 'history_steps'])('sends nothing more without a choice for %s', (origin) => {
    expect(queueInput(choice(origin))).not.toHaveProperty('project');
    expect(immediateInput(choice(origin))).not.toHaveProperty('project');
  });

  it('sends a choice of the prompt or of none as it is', () => {
    expect(queueInput({ ...choice('upload'), project: { use: 'none' } })).toMatchObject({ project: { use: 'none' } });
    expect(queueInput({ ...choice('upload'), project: { use: 'prompt' } })).toMatchObject({ project: { use: 'prompt' } });
  });

  it('keeps the choice beside a wait', () => {
    expect(queueInput({ ...choice('upload'), after: ['tail'], project: pick })).toEqual({ name: 'one.md', content: '# Device', after: ['tail'], project: pick });
  });

  const detail = (content: string | null, project?: string) => ({ content, ...(project ? { project: { id: project } } : {}) }) as unknown as HistoryDetail;
  const none = { text: '', waiting: undefined, detail: undefined, edited: null };

  it('reads what a written or uploaded text says', () => {
    expect(ownProject('write', { ...none, text: '# Plain' })).toEqual({ id: '', from: 'prompt' });
    expect(ownProject('upload', { ...none, text: '---\nproject: shop\n---\n# Go' })).toEqual({ id: 'shop', from: 'prompt' });
    expect(ownProject('upload', { ...none, text: '---\nproject:\n---\n# Go' })).toEqual({ id: '', from: 'prompt' });
    expect(ownProject('upload', { ...none, text: '---\nproject: {a: 1}\n---\n# Go' })).toEqual({ id: null, from: 'prompt' });
  });

  it('reads a waiting file once it is there, and does not know before', () => {
    expect(ownProject('waiting', none)).toEqual({ id: null, from: 'prompt' });
    expect(ownProject('waiting', { ...none, waiting: '---\nproject: shop\n---\n' })).toEqual({ id: 'shop', from: 'prompt' });
    expect(ownProject('waiting', { ...none, waiting: '# Plain' })).toEqual({ id: '', from: 'prompt' });
  });

  it('takes the project of the step of an old run', () => {
    expect(ownProject('history', none)).toEqual({ id: null, from: 'run' });
    expect(ownProject('history', { ...none, detail: detail('# Plain') })).toEqual({ id: '', from: 'run' });
    expect(ownProject('history', { ...none, detail: detail('# Plain', 'shop') })).toEqual({ id: 'shop', from: 'run' });
    expect(ownProject('history', { ...none, detail: detail('# Plain', 'shop'), edited: '# Plain' })).toEqual({ id: 'shop', from: 'run' });
  });

  it('lets an edited text decide when it names another project than the kept text', () => {
    const kept = detail('---\nproject: shop\n---\n# Go', 'shop');
    expect(ownProject('history', { ...none, detail: kept, edited: '---\nproject: shop\n---\n# Go more' })).toEqual({ id: 'shop', from: 'run' });
    expect(ownProject('history', { ...none, detail: kept, edited: '---\nproject: blog\n---\n# Go' })).toEqual({ id: 'blog', from: 'prompt' });
    expect(ownProject('history', { ...none, detail: kept, edited: '# Go' })).toEqual({ id: '', from: 'prompt' });
    expect(ownProject('history', { ...none, detail: detail('# Go', 'shop'), edited: '---\nproject: shop\n---\n# Go' })).toEqual({ id: 'shop', from: 'prompt' });
  });

  it.each([
    ['an empty key was added', '# Go', '---\nproject:\n---\n# Go'],
    ['an empty key was taken out', '---\nproject:\n---\n# Go', '# Go'],
    ['null stands for the empty key', '---\nproject: null\n---\n# Go', '---\nproject:\n---\n# Go']
  ])('keeps the project of the run when %s, as the service does', (_name, before, edited) => {
    expect(ownProject('history', { ...none, detail: detail(before, 'shop'), edited })).toEqual({ id: 'shop', from: 'run' });
  });

  it('does not know the project of several steps', () => {
    expect(ownProject('history_steps', { ...none, detail: detail('# Go', 'shop') })).toEqual({ id: null, from: 'run' });
  });

  it('knows the text it can read', () => {
    expect(knownText('write', { ...none, text: 'w' })).toBe('w');
    expect(knownText('waiting', { ...none, waiting: 'x' })).toBe('x');
    expect(knownText('waiting', none)).toBeNull();
    expect(knownText('history', { ...none, detail: detail('kept') })).toBe('kept');
    expect(knownText('history', { ...none, detail: detail('kept'), edited: 'changed' })).toBe('changed');
    expect(knownText('history_steps', none)).toBeNull();
    expect(knownText('', none)).toBeNull();
  });

  it('sees an output_dir with a value, and only that', () => {
    expect(namesOutputDir('---\noutput_dir: out\n---\n')).toBe(true);
    expect(namesOutputDir('---\noutput_dir:\n---\n')).toBe(false);
    expect(namesOutputDir('# Plain')).toBe(false);
    expect(namesOutputDir('---\noutput_dir: {a: 1}\n---\n')).toBe(false);
    expect(namesOutputDir(null)).toBe(false);
  });
});
