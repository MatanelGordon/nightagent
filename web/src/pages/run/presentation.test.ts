import { describe, expect, it } from 'vitest';
import { runTriggerLabel } from './presentation';

describe('run presentation', () => {
  it('calls the immediate trigger Run now', () => {
    expect(runTriggerLabel({ trigger: 'immediate' } as never)).toBe('Run now');
  });
});
