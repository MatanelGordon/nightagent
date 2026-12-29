import { fireEvent, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import FilterChoice from './FilterChoice.svelte';

const choices = (count: number) => [{ value: null, label: 'From anywhere' }, ...Array.from({ length: count - 1 }, (_, at) => ({ value: `s${at}`, label: `Source ${at}` }))];

describe('FilterChoice', () => {
  it('is a row of chips up to five choices, with the chosen one pressed', async () => {
    const onchange = vi.fn();
    render(FilterChoice, { label: 'Filter by where it came from', options: choices(5), value: 's1', onchange });
    const group = screen.getByRole('group', { name: 'Filter by where it came from' });
    expect(within(group).getAllByRole('button')).toHaveLength(5);
    expect(within(group).getByRole('button', { name: 'Source 1' })).toHaveAttribute('aria-pressed', 'true');
    expect(within(group).getByRole('button', { name: 'From anywhere' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByRole('combobox')).toBeNull();
    await userEvent.setup().click(within(group).getByRole('button', { name: 'From anywhere' }));
    expect(onchange.mock.calls).toEqual([[null]]);
  });

  it('is a list beyond five choices, named like the chips were', async () => {
    const onchange = vi.fn();
    render(FilterChoice, { label: 'Filter by where it came from', options: choices(6), value: 's3', onchange });
    const list = screen.getByRole('combobox', { name: 'Filter by where it came from' });
    expect(screen.queryByRole('group')).toBeNull();
    expect(within(list).getAllByRole('option')).toHaveLength(6);
    expect((within(list).getByRole('option', { name: 'Source 3' }) as HTMLOptionElement).selected).toBe(true);
    await fireEvent.change(list, { target: { value: '0' } });
    await fireEvent.change(list, { target: { value: '2' } });
    expect(onchange.mock.calls).toEqual([[null], ['s1']]);
  });
});
