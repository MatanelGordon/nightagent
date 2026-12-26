import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import HistoryState from './HistoryState.svelte';

describe('the state of a past prompt', () => {
  it.each([
    ['failed', 'Failed', 'text-bad', '#i-x'],
    ['done', 'Done', 'text-ok', '#i-check'],
    ['waiting_for_budget', 'Waiting for budget', 'text-warn', '#i-pause'],
    ['not_started', 'Not started', 'text-muted', '#i-arrow'],
    ['odd', 'odd', 'text-muted', '#i-clock']
  ])('shows %s as a pill with an icon', (state, word, colour, icon) => {
    const view = render(HistoryState, { state });
    const pill = screen.getByRole('status');
    expect(pill).toHaveTextContent(word);
    expect(pill).toHaveClass(colour, 'rounded-full');
    expect(pill).toHaveAttribute('aria-live', 'off');
    expect(pill.querySelector('use')).toHaveAttribute('href', icon);
    expect(view.container.querySelector('.dot')).toBeNull();
  });
});
