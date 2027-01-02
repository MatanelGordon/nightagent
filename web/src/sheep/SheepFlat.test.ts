import { render } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import SheepFlat from './SheepFlat.svelte';

it('draws the heads and legs in a colour that shows on the night page', () => {
  const { container } = render(SheepFlat, { levels: [0, 0, 0, 0, 0], places: null });
  const strokes = [...container.querySelectorAll('circle[fill="var(--color-ink-800)"], g[stroke-width="3"] > line')].map((one) => (one.getAttribute('stroke') ?? one.parentElement?.getAttribute('stroke')));
  expect(strokes.length).toBeGreaterThan(0);
  expect(strokes.every((stroke) => stroke === 'var(--color-faint)')).toBe(true);
});
