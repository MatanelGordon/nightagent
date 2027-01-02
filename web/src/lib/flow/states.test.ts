import { describe, expect, it } from 'vitest';
import { folderWait, laneWait, laneWords, standingHelp } from './states';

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
    expect(laneWords(step)).toEqual(words);
  });

  it('has the hover text of those words, and none for others', () => {
    expect(standingHelp(laneWait.text)).toBe(lane.help);
    expect(standingHelp(folderWait.text)).toBe(folder.help);
    expect(standingHelp('Next')).toBe('');
  });
});
