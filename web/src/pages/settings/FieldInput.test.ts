import { cleanup, render, screen } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import FieldInput from './FieldInput.svelte';

afterEach(cleanup);

describe('FieldInput', () => {
  it('shows the unit of a number beside its input and names it for a screen reader', () => {
    const field = { key: 'context_window', label: 'Context window', help: 'Tokens available to input and output together.', type: 'number', unit: 'tokens' };
    render(FieldInput, { field, value: 64000, onchange: vi.fn() });
    const unit = document.querySelector('[data-unit]')!;
    expect(unit).toHaveTextContent('tokens');
    expect(screen.getByLabelText('Context window', { selector: 'input' }).getAttribute('aria-describedby')).toContain(unit.id);
  });

  it('shows no unit for a field without one', () => {
    render(FieldInput, { field: { key: 'model', label: 'Model ID', help: '', type: 'text' }, value: 'a', onchange: vi.fn() });
    expect(document.querySelector('[data-unit]')).toBeNull();
  });
});
