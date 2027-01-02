import { describe, expect, it } from 'vitest';
import { folderWait, laneWait, laneWords, standingHelp } from './states';
import type { StepBehind } from './types';

describe('what a step waits for', () => {
  const lane = { label: 'Waiting for a free lane', help: 'It is ready. Prompts at once (Settings, Harness) are all in use.' };
  const folder = { label: 'Waiting for the folder', help: 'Its output folder does not answer. It goes on by itself when the disk or the network share is back.' };
  it.each([
    ['a ready step without a lane', { status: 'queued', waits_for: 'lane' as const }, lane],
    ['a running step whose folder does not answer', { status: 'running', waits_for: 'folder' as const }, folder],
    ['a running step, whatever the lanes', { status: 'running', waits_for: 'lane' as const }, {}],
    ['a queued step, whatever the folder', { status: 'queued', waits_for: 'folder' as const }, {}],
    ['a canceled step', { status: 'canceled', waits_for: 'folder' as const }, {}],
    ['a step that waits for nothing', { status: 'running' }, {}]
  ])('has the words of %s', (_name, step, words) => {
    expect(laneWords(step)).toEqual(Object.keys(words).length ? { ...words, whole: true, class: 'max-w-full' } : words);
  });

  it('has the hover text of those words, and none for others', () => {
    expect(standingHelp(laneWait.text)).toBe(lane.help);
    expect(standingHelp(folderWait.text)).toBe(folder.help);
    expect(standingHelp('Next')).toBe('');
  });

  const behind: StepBehind = { run: '2026-12-26_0000', step: '1a-plan.md', label: '1a', project: 'Web shop' };
  const sentence = 'Another prompt works in the same folder. One prompt at a time works there (Settings, Projects).';
  it('says which step a queued step waits for in its project, and where the folder is shared', () => {
    const words = { label: 'Waits for 1a in Web shop', help: `Waits for 1a in Web shop. ${sentence}` };
    expect(laneWords({ status: 'queued', waits_for: 'project', behind })).toEqual({ ...words, whole: true, class: 'max-w-full' });
    expect(standingHelp(words.label)).toBe(words.help);
  });

  it('has words for a project wait without the step behind, and none for a running step', () => {
    const words = { label: 'Waits for another prompt in the project', help: `Waits for another prompt in the project. ${sentence}` };
    expect(laneWords({ status: 'queued', waits_for: 'project' })).toEqual({ ...words, whole: true, class: 'max-w-full' });
    expect(standingHelp(words.label)).toBe(words.help);
    expect(laneWords({ status: 'running', waits_for: 'project', behind })).toEqual({});
  });

  it.each([
    ['a file name without .md', '1b-docs', 'Web shop'],
    ['a file name with spaces', 'my big plan', 'Web shop'],
    ['a name with " in " in it', 'plan in depth', 'Web in shop']
  ])('has the help of the sentence for %s', (_name, label, project) => {
    const text = `Waits for ${label} in ${project}`;
    expect(laneWords({ status: 'queued', waits_for: 'project', behind: { ...behind, label, project } }).help).toBe(`${text}. ${sentence}`);
    expect(standingHelp(text)).toBe(`${text}. ${sentence}`);
  });

  it('gives no project help for the usage-limit words', () => {
    expect(standingHelp('Waits for the usage limit until 00:30 UTC')).toBe('');
    expect(standingHelp('Waits for the usage limit')).toBe('');
  });
});
