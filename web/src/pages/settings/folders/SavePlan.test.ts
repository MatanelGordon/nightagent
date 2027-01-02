import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import SavePlan from './SavePlan.svelte';
import { foldersView } from './folder-test-data';

describe('what Save does', () => {
  it('dims the plan of the earlier paths while the new one is on the way', async () => {
    const view = render(SavePlan, { view: foldersView({ logs: '/var/log/night' }), checking: true });
    const plan = screen.getByRole('region', { name: 'What Save does' });
    expect(plan).toHaveAttribute('aria-busy', 'true');
    expect(plan).toHaveClass('opacity-50');
    await view.rerender({ checking: false });
    expect(plan).not.toHaveClass('opacity-50');
  });
});
