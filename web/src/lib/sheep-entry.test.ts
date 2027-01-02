import { afterEach, describe, expect, it, vi } from 'vitest';
import { leaveSheepEntry } from './sheep-entry';

describe('leaving a sheep entry at start', () => {
  afterEach(() => vi.restoreAllMocks());

  it('steps back off an entry that the sheep page marked, after a reload', () => {
    window.history.replaceState({ nightagentSheep: true, nightagentSheepAt: window.location.origin + '/#prompts' }, '', '/#prompts');
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => undefined);
    leaveSheepEntry();
    expect(back).toHaveBeenCalledOnce();
  });

  it('leaves an entry alone when it was copied to another address (the page has gone on since)', () => {
    window.history.replaceState({ nightagentSheep: true, nightagentSheepAt: window.location.origin + '/#settings' }, '', '/#settings/models');
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => undefined);
    leaveSheepEntry();
    expect(back).not.toHaveBeenCalled();
  });

  it('leaves any other entry alone', () => {
    window.history.replaceState({ nightagentEntry: 1 }, '', '/#prompts');
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => undefined);
    leaveSheepEntry();
    window.history.replaceState(null, '', '/#prompts');
    leaveSheepEntry();
    expect(back).not.toHaveBeenCalled();
  });
});
