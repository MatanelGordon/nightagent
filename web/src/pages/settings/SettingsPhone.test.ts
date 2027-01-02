import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { goBack, visit } from '../../lib/ui/test-history';
import SettingsPage from './SettingsPage.svelte';

const values = {
  schedule: { windows: [], days: [], start: '17:00', stop_after: '', timezone: 'UTC' },
  logs: { level: 'info', file_mb: 10, keep_days: 30, total_mb: 200, step_max_mb: 200, step_keep_days: 7 }
};
function service() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname.replace('/api/', '');
    if (path === 'settings') return Response.json({ values, etag: '"1"', environment: {}, harness_presets: [] });
    return Response.json({ start: { ok: true } });
  }));
}
// What a phone hides: the classes that take a part off the screen below the tablet width.
const offPhone = (element: Element | null) => element?.classList.contains('max-tab:hidden');
const list = () => screen.getByRole('navigation', { name: 'Settings sections' });
const page = () => document.querySelector('[data-section-page]');

afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('Settings on a phone', () => {
  it('shows the list of sections alone at #settings, and a tap opens the section page in its place', async () => {
    service();
    window.location.hash = '#settings';
    render(SettingsPage);
    await screen.findByRole('tab', { name: 'Activity' });
    expect(offPhone(list())).toBe(false);
    expect(offPhone(page())).toBe(true);

    await fireEvent.click(screen.getByRole('tab', { name: 'Activity' }));

    expect(offPhone(list())).toBe(true);
    expect(offPhone(page())).toBe(false);
    expect(window.location.hash).toBe('#settings/logs');
    expect(screen.getByRole('heading', { name: 'Activity', level: 2 })).toBeInTheDocument();
  });

  it('goes back to the list with All settings, and keeps what was typed', async () => {
    service();
    window.location.hash = '#settings/logs';
    render(SettingsPage);
    await screen.findByRole('tab', { name: 'Activity' });
    expect(offPhone(list())).toBe(true);
    await fireEvent.input(document.querySelector('[data-key="logs.keep_days"]')!, { target: { value: '31' } });

    const back = screen.getByRole('button', { name: 'All settings' });
    expect(back).toHaveClass('tab:hidden');
    await fireEvent.click(back);

    expect(offPhone(list())).toBe(false);
    expect(offPhone(page())).toBe(true);
    expect(window.location.hash).toBe('#settings');
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toBeInTheDocument();
    await fireEvent.click(screen.getByRole('tab', { name: 'Activity' }));
    expect(document.querySelector('[data-key="logs.keep_days"]')).toHaveValue(31);
  });

  it('opens the list again when the address loses its section', async () => {
    service();
    window.location.hash = '#settings/logs';
    render(SettingsPage);
    await screen.findByRole('tab', { name: 'Activity' });
    window.location.hash = '#settings';
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await vi.waitFor(() => expect(offPhone(list())).toBe(false));
    expect(offPhone(page())).toBe(true);
  });

  const narrow = () => vi.stubGlobal('matchMedia', () => ({ matches: true }));

  it('puts the focus on the way back when a section is tapped, and the phone\'s Back returns to the list', async () => {
    service();
    narrow();
    window.location.hash = '#settings';
    render(SettingsPage);
    const entries = window.history.length;
    await fireEvent.click(await screen.findByRole('tab', { name: 'Activity' }));
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'All settings' })).toHaveFocus());
    expect(window.history.length).toBe(entries + 1);

    window.history.back();

    await vi.waitFor(() => expect(offPhone(list())).toBe(false));
    expect(offPhone(page())).toBe(true);
    expect(window.location.hash).toBe('#settings');
  });

  it('asks before the phone\'s Back drops a typed output note', async () => {
    const note = { text: 'In {output_dir}', default_text: 'In {output_dir}', is_default: true, path: '/srv/output.txt', editable: true, problem: '', output_dir: '' };
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input)).pathname.replace('/api/', '');
      if (path === 'settings') return Response.json({ values: { ...values, harness: { output_dir: '' } }, etag: '"1"', environment: {}, harness_presets: [] });
      if (path === 'output-note') return Response.json(note, { headers: { ETag: '"1"' } });
      return Response.json({ start: { ok: true } });
    }));
    narrow();
    await visit('#runs', '#settings');
    render(SettingsPage);
    await fireEvent.click(await screen.findByRole('tab', { name: 'Harness' }));
    await fireEvent.click(await screen.findByRole('button', { name: 'Edit the note' }));
    await fireEvent.input(screen.getByRole('textbox', { name: 'Output note' }), { target: { value: 'Mine {output_dir}' } });
    await goBack();
    await fireEvent.click(await screen.findByRole('button', { name: 'Keep editing' }));
    await vi.waitFor(() => expect(window.location.hash).toBe('#settings/harness'));
    expect(screen.getByRole('textbox', { name: 'Output note' })).toHaveValue('Mine {output_dir}');
    await goBack();
    await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard' }));
    await vi.waitFor(() => expect(window.location.hash).toBe('#settings'));
    expect(offPhone(list())).toBe(false);
  });

  it('gives Working hours an address of its own, so that a reload or a link opens it and not the list', async () => {
    service();
    narrow();
    window.location.hash = '#settings';
    render(SettingsPage);
    await fireEvent.click(await screen.findByRole('tab', { name: 'Working hours' }));
    expect(window.location.hash).toBe('#settings/schedule');
    expect(offPhone(page())).toBe(false);
  });

  it('walks the list with the arrow keys without opening a section', async () => {
    service();
    narrow();
    window.location.hash = '#settings';
    render(SettingsPage);
    const first = await screen.findByRole('tab', { name: 'Working hours' });
    first.focus();
    await fireEvent.keyDown(first, { key: 'ArrowDown' });
    await vi.waitFor(() => expect(first).not.toHaveFocus());
    expect(document.activeElement).toHaveAttribute('role', 'tab');
    expect(offPhone(list())).toBe(false);
    expect(offPhone(page())).toBe(true);
    expect(window.location.hash).toBe('#settings');
  });
});
