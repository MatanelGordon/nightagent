import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import SettingsPage from './SettingsPage.svelte';

const text = 'harness.output_dir must not be or pass through a symbolic link whose target does not exist (/x/out): lstat failed';
const shown = 'Output folder must not be or pass through a symbolic link whose target does not exist (/x/out): lstat failed';

// service answers GET and PUT of settings with the warnings it is given (none when the key is left out).
function service(first?: Array<{ setting: string; text: string }>, afterSave?: Array<{ setting: string; text: string }>) {
  const values = { harness: { output_dir: '/x/out' }, schedule: { windows: [], days: ['Monday'], start: '22:30', stop_after: '06:00' } };
  const answer = (warnings?: unknown) => Response.json({ values, etag: '"1"', environment: {}, harness_presets: [], restart_required: false, ...(warnings ? { warnings } : {}) });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = `${init?.method ?? 'GET'} ${new URL(String(input)).pathname.replace('/api/', '')}`;
    if (call === 'GET settings') return answer(first);
    if (call === 'PUT settings') return answer(afterSave);
    return Response.json({ start: { ok: true } });
  }));
}
const open = async () => { render(SettingsPage); await fireEvent.click(await screen.findByRole('tab', { name: 'Harness' })); return screen.findByLabelText('Output folder'); };

afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('Settings warnings', () => {
  it('shows the warning under its field with the label and links it', async () => {
    service([{ setting: 'harness.output_dir', text }]);
    const input = await open();
    const note = await screen.findByRole('status');
    expect(note).toHaveTextContent(shown);
    expect(note).toHaveClass('text-warn');
    expect(input.getAttribute('aria-describedby')).toContain(note.id);
  });

  it('shows nothing without warnings or without the key', async () => {
    service([]);
    await open();
    expect(screen.queryByRole('status')).toBeNull();
    vi.unstubAllGlobals();
    service();
    document.body.innerHTML = '';
    await open();
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('hides it while the field has an unsaved change', async () => {
    service([{ setting: 'harness.output_dir', text }]);
    const input = await open();
    await screen.findByRole('status');
    await fireEvent.input(input, { target: { value: '/y' } });
    expect(screen.queryByRole('status')).toBeNull();
    expect(input.getAttribute('aria-describedby')).toBeNull();
    await fireEvent.input(input, { target: { value: '/x/out' } });
    expect(await screen.findByRole('status')).toHaveTextContent(shown);
  });

  it('replaces the warnings by those of the answer to a save', async () => {
    service([{ setting: 'harness.output_dir', text }], []);
    const input = await open();
    await screen.findByRole('status');
    await fireEvent.input(input, { target: { value: '/y' } });
    await fireEvent.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    await screen.findByText('Settings saved.');
    expect(screen.queryByText(shown)).toBeNull();
    expect(input.getAttribute('aria-describedby')).toBeNull();
  });

  it('marks the Harness tab, and reads the warnings again when it is opened or the page is shown', async () => {
    service([{ setting: 'harness.output_dir', text }]);
    render(SettingsPage);
    const tab = await screen.findByRole('tab', { name: 'Harness' });
    await waitFor(() => expect(within(tab).getByLabelText('Warning')).toBeInTheDocument());
    service([]);
    await fireEvent.click(tab);
    await waitFor(() => expect(within(tab).queryByLabelText('Warning')).toBeNull());
    expect(screen.queryByText(shown)).toBeNull();
    service([{ setting: 'harness.output_dir', text }]);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(await screen.findByText(shown)).toHaveAttribute('role', 'status');
  });

  it('shows the warning of the answer to a save', async () => {
    service([], [{ setting: 'harness.output_dir', text: 'harness.output_dir cannot be checked' }]);
    const input = await open();
    await fireEvent.input(input, { target: { value: '/y' } });
    await fireEvent.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    await screen.findByText('Settings saved.');
    expect(await screen.findByText('Output folder cannot be checked')).toHaveAttribute('role', 'status');
  });
});
