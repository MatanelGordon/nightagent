import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import AssistantPrompt from './AssistantPrompt.svelte';

function mount(value: string, props: Record<string, unknown> = {}) {
  const oninput = vi.fn();
  const view = render(AssistantPrompt, { id: 'prompt', value, shipped: 'Shipped text.', oninput, ...props });
  return { oninput, ...view };
}
const box = () => document.getElementById('prompt') as HTMLTextAreaElement;

describe('AssistantPrompt', () => {
  it('shows the shipped instructions while there are no own ones', () => {
    mount('');
    expect(box()).toHaveValue('Shipped text.');
    expect(screen.getByText(/The shipped instructions are used/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Reset to default' })).toBeDisabled();
  });

  it('shows the own instructions and resets them to the shipped ones', async () => {
    const user = userEvent.setup();
    const { oninput } = mount('Mine.');
    expect(box()).toHaveValue('Mine.');
    expect(screen.getByText(/Your own instructions are used/)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Reset to default' }));
    expect(oninput).toHaveBeenLastCalledWith('');
  });

  it('passes an edit on as the own instructions, and the shipped text again as empty', async () => {
    const user = userEvent.setup();
    const { oninput } = mount('');
    await user.type(box(), '!');
    expect(oninput).toHaveBeenLastCalledWith('Shipped text.!');
    const second = mount('Shipped text.!', { id: 'other' });
    await user.type(document.getElementById('other') as HTMLTextAreaElement, '{Backspace}');
    expect(second.oninput).toHaveBeenLastCalledWith('');
  });

  it('waits for the shipped text, and is read-only when locked', () => {
    mount('', { shipped: null, locked: true });
    expect(box()).toHaveAttribute('placeholder', 'Loading the shipped instructions…');
    expect(box()).toHaveAttribute('readonly');
    expect(screen.getByRole('button', { name: 'Reset to default' })).toBeDisabled();
  });

  it('counts the characters against the limit', () => {
    mount('abc', { max: 10 });
    expect(screen.getByText(/3 of 10 characters/)).toBeVisible();
    expect(box()).toHaveAttribute('maxlength', '10');
  });
});
