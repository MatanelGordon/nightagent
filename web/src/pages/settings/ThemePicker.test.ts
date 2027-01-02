import { render, screen } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ThemePicker from './ThemePicker.svelte';

afterEach(() => vi.unstubAllGlobals());

describe('ThemePicker', () => {
  it('tells the focused sample from the checked one by shape, not by colour alone', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ folder: '/home/night/config/themes', themes: [] })));
    const { container } = render(ThemePicker, { value: '' });
    await screen.findAllByRole('radio');
    const sample = container.querySelector('.theme-sample')!;
    expect(sample).toHaveClass('peer-checked:outline-2', 'peer-checked:outline-offset-2', 'peer-checked:outline-accent');
    expect(sample).toHaveClass('peer-focus-visible:outline-4', 'peer-focus-visible:outline-offset-4');
    expect(sample).not.toHaveClass('peer-focus-visible:outline-2');
  });
});
