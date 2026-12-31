import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import PromptEditor from './PromptEditor.svelte';
import { cursorAt, fileTitle, lineCount } from './prompt-editor';

const field = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Prompt text' });
const numbers = () => document.querySelectorAll('.editor-lines > div').length;

describe('PromptEditor', () => {
  it('has two editor tabs that name their panel and follow the arrow keys', async () => {
    const user = userEvent.setup();
    render(PromptEditor, { props: { body: '# Plan' } });
    const write = screen.getByRole('tab', { name: 'Write' });
    const preview = screen.getByRole('tab', { name: 'Preview' });
    expect(screen.getByRole('tablist', { name: 'Editor view' })).toBeVisible();
    expect(write).toHaveAttribute('aria-selected', 'true');
    expect(preview).toHaveAttribute('tabindex', '-1');
    expect(screen.getByRole('tabpanel', { name: 'Write' })).toContainElement(field());
    expect(write).toHaveAttribute('aria-controls', screen.getByRole('tabpanel').id);

    write.focus();
    await user.keyboard('{ArrowRight}');
    expect(preview).toHaveFocus();
    expect(preview).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tabpanel', { name: 'Preview' })).toContainElement(screen.getByRole('heading', { name: 'Plan' }));
    expect(screen.queryByRole('textbox')).toBeNull();
    // There is no cursor in the preview.
    expect(screen.queryByText(/^Ln /)).toBeNull();
    expect(screen.getByText('1 line')).toBeVisible();
    await user.keyboard('{Home}');
    expect(write).toHaveFocus();
    expect(field()).toHaveValue('# Plan');
  });

  it('shows the file name, and a dot only while there are unsaved changes', async () => {
    const view = render(PromptEditor, { props: { name: 'plan.md' } });
    expect(screen.getByText('plan.md')).toBeVisible();
    expect(screen.queryByRole('img', { name: 'Unsaved changes' })).toBeNull();
    await view.rerender({ dirty: true });
    expect(screen.getByRole('img', { name: 'Unsaved changes' })).toBeVisible();
    await view.rerender({ name: '', dirty: false });
    expect(screen.getByText('untitled.md')).toBeVisible();
    expect(screen.queryByRole('img', { name: 'Unsaved changes' })).toBeNull();
  });

  it('draws the window lights as decoration', () => {
    render(PromptEditor);
    const lights = document.querySelector('.editor-lights')!;
    expect(lights).toHaveAttribute('aria-hidden', 'true');
    expect(lights.querySelectorAll('button, a, [tabindex]')).toHaveLength(0);
  });

  it('counts the lines and follows the cursor', async () => {
    const onedit = vi.fn();
    const view = render(PromptEditor, { props: { body: 'one\ntwo\nthree', onedit } });
    expect(screen.getByText('3 lines')).toBeVisible();
    expect(numbers()).toBe(3);
    field().setSelectionRange(5, 5);
    await fireEvent(document, new Event('selectionchange'));
    expect(screen.getByText('Ln 2, Col 2')).toBeVisible();
    // The moving end of a selection is where the cursor is.
    field().setSelectionRange(1, 10, 'backward');
    await fireEvent(document, new Event('selectionchange'));
    expect(screen.getByText('Ln 1, Col 2')).toBeVisible();
    field().setSelectionRange(1, 10, 'forward');
    await fireEvent(document, new Event('selectionchange'));
    expect(screen.getByText('Ln 3, Col 3')).toBeVisible();

    await fireEvent.input(field(), { target: { value: 'one\n' } });
    expect(onedit).toHaveBeenCalledWith('one\n');
    expect(screen.getByText('Ln 2, Col 1')).toBeVisible();
    await view.rerender({ body: 'one' });
    expect(screen.getByText('1 line')).toBeVisible();
    expect(screen.getByText('Ln 1, Col 4')).toBeVisible();
  });

  it('passes on what a form says about the field', () => {
    render(PromptEditor, { props: { id: 'schedule-prompt', label: 'Prompt', required: true, readOnly: true, invalid: true, describedby: 'why' } });
    const input = screen.getByRole('textbox', { name: 'Prompt' });
    expect(input).toHaveAttribute('id', 'schedule-prompt');
    expect(input).toBeRequired();
    expect(input).toHaveAttribute('readonly');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).toHaveAttribute('aria-describedby', 'why');
  });

  it('leaves out the line numbers of a very long text', () => {
    render(PromptEditor, { props: { body: '\n'.repeat(5000) } });
    expect(screen.getByText('5,001 lines')).toBeVisible();
    expect(numbers()).toBe(0);
  });
});

describe('prompt editor values', () => {
  it('counts lines and columns from 1', () => {
    expect(cursorAt('', 0)).toEqual({ line: 1, column: 1 });
    expect(cursorAt('ab\ncd', 2)).toEqual({ line: 1, column: 3 });
    expect(cursorAt('ab\ncd', 3)).toEqual({ line: 2, column: 1 });
    expect(lineCount('')).toBe(1);
    expect(lineCount('a\r\nb\n')).toBe(3);
  });

  it('names the file as it is, and a new one untitled.md', () => {
    expect(fileTitle(' ')).toBe('untitled.md');
    expect(fileTitle(' review ')).toBe('review');
  });
});
