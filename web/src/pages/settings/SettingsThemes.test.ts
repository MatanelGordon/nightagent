import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import { builtInTheme, type Theme } from '../../lib/theme';
import type { SettingsValues } from './metadata';
import { interfaceKey, showInterface } from '../../lib/interface';
import SettingsPage from './SettingsPage.svelte';

const json = (body: unknown, status = 200) => Response.json(body, { status });
const folder = '/home/night/config/themes';
const shipped: Theme[] = [
  { name: 'christmas', title: 'Christmas', colors: { ground: '#0a1b14', panel: '#11291f', text: '#f6ecd9', accent: '#f47c88' }, radius: '4px' },
  { name: 'cyber', title: 'Cyber', colors: { ground: '#040704', panel: '', text: '#c9f7d0', accent: '#33ff66' }, radius: '0px' }
];

// service is a NightAgent with the saved theme and the themes of its folder. listing answers GET themes instead.
function service(theme = '', environment: Record<string, string> = {}, listing?: () => Response) {
  const state = { values: { schedule: { windows: [], days: [], start: '17:00', stop_after: '', timezone: 'UTC' }, ui: { theme } } as SettingsValues, tag: 1, puts: [] as SettingsValues[] };
  const settings = () => json({ values: state.values, etag: `"${state.tag}"`, environment, harness_presets: [], restart_required: false });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = `${init?.method ?? 'GET'} ${new URL(String(input)).pathname.replace('/api/', '')}`;
    switch (call) {
      case 'GET settings': return settings();
      case 'GET themes': return listing?.() ?? json({ folder, themes: shipped });
      case 'PUT settings': {
        const body = JSON.parse(String(init?.body)) as SettingsValues;
        state.puts.push(body);
        state.values = { ...state.values, ...body };
        state.tag += 1;
        return settings();
      }
      case 'GET status': return json({ start: { ok: true } });
      default: return json({ error: `unexpected ${call}` }, 404);
    }
  }));
  return state;
}

// The theme that the page wears: the last sheet, which is the one of index.html until Settings shows another.
const worn = () => [...document.querySelectorAll<HTMLLinkElement>('link[data-theme-sheet]')].at(-1)?.getAttribute('href');
async function appearance() {
  const view = render(SettingsPage);
  await fireEvent.click(await screen.findByRole('tab', { name: 'Appearance' }));
  return { view, group: await screen.findByRole('radiogroup', { name: 'Theme' }) };
}
const radio = (group: HTMLElement, name: string) => within(group).getByRole('radio', { name }) as HTMLInputElement;
const bar = () => screen.getByRole('region', { name: 'Unsaved changes' });

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  document.body.insertAdjacentHTML('afterbegin', '<link rel="stylesheet" href="./theme.css" data-theme-sheet>');
});
afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; document.querySelectorAll('link[data-theme-sheet]').forEach((sheet) => sheet.remove()); });

describe('Settings › Appearance', () => {
  it('offers the built-in look and each file as a choice with its title, and says where the files are', async () => {
    service();
    const { group } = await appearance();
    await waitFor(() => expect(within(group).getAllByRole('radio').map((item) => item.closest('label')?.textContent?.trim())).toEqual(['NightAgent', 'Christmas', 'Cyber']));
    expect(radio(group, 'NightAgent').checked).toBe(true);
    const panel = screen.getByRole('tabpanel');
    expect(panel.textContent?.replace(/\s+/g, ' ')).toContain(`Each theme is a CSS file in ${folder}. Change one or copy it to add your own.`);
    expect(within(panel).queryByRole('status')).toBeNull();
    // Each sample is in the colours and the corners of its own file, and in the built-in ones where the file says nothing.
    const sample = (name: string) => group.querySelector<HTMLElement>(`[data-theme="${name}"] .theme-sample`)!.style;
    expect([sample('cyber').getPropertyValue('--sample-ground'), sample('cyber').getPropertyValue('--sample-panel'), sample('cyber').getPropertyValue('--sample-radius')]).toEqual(['#040704', builtInTheme.colors.panel, '0px']);
    expect(sample('').getPropertyValue('--sample-accent')).toBe(builtInTheme.colors.accent);
  });

  it('offers the choice between Classic and Moon, with Classic marked', async () => {
    service();
    await appearance();
    const choice = await screen.findByRole('group', { name: 'Interface' });
    expect(within(choice).getByRole('button', { name: 'Classic' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(choice).getByRole('button', { name: 'Moon' }).getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByText(/remembered in this browser only/)).toBeTruthy();
  });

  it('marks the interface that is on screen, not the one another tab or a cancelled switch has stored', async () => {
    service();
    window.localStorage.setItem(interfaceKey, 'moon');
    try {
      const { view } = await appearance();
      const marked = async () => within(await screen.findByRole('group', { name: 'Interface' })).getByRole('button', { pressed: true }).textContent;
      expect(await marked()).toBe('Classic');
      view.unmount();
      window.localStorage.removeItem(interfaceKey);
      showInterface('moon'); // Settings in front of the Moon home
      await appearance();
      expect(await marked()).toBe('Moon');
    } finally {
      showInterface('classic');
      window.localStorage.removeItem(interfaceKey);
    }
  });

  it('shows a chosen theme on the whole page at once, and Save keeps it', async () => {
    const state = service();
    const { group } = await appearance();
    await fireEvent.click(await within(group).findByRole('radio', { name: 'Cyber' }));
    expect(worn()).toBe('./theme.css?name=cyber');
    expect(bar()).toHaveTextContent('1 change');
    await fireEvent.click(within(bar()).getByRole('button', { name: 'Save' }));
    await screen.findByText('Settings saved.');
    expect(state.puts).toEqual([{ ui: { theme: 'cyber' } }]);
    expect(worn()).toBe('./theme.css?name=cyber');
    expect(radio(group, 'Cyber').checked).toBe(true);
  });

  it('brings the saved theme back with Discard', async () => {
    const state = service('christmas');
    const { group } = await appearance();
    await fireEvent.click(await within(group).findByRole('radio', { name: 'NightAgent' }));
    expect(worn()).toBe('./theme.css?name=');
    await fireEvent.click(within(bar()).getByRole('button', { name: 'Discard' }));
    expect(worn()).toBe('./theme.css?name=christmas');
    await waitFor(() => expect(radio(group, 'Christmas').checked).toBe(true));
    expect(state.puts).toEqual([]);
  });

  it('brings the saved theme back when Settings is left with a theme that was only tried', async () => {
    service('christmas');
    const { view, group } = await appearance();
    await fireEvent.click(await within(group).findByRole('radio', { name: 'Cyber' }));
    expect(worn()).toBe('./theme.css?name=cyber');
    view.unmount();
    expect(worn()).toBe('./theme.css?name=christmas');
  });

  it('says which file is missing when the saved theme cannot be read, and still offers the others', async () => {
    service('gone');
    const { group } = await appearance();
    expect(await screen.findByRole('status')).toHaveTextContent('The file gone.css is missing from the folder below or cannot be read, so the page has the look of NightAgent. Put the file back or choose another theme.');
    expect(within(group).getAllByRole('radio').filter((item) => (item as HTMLInputElement).checked)).toEqual([]);
    await fireEvent.click(radio(group, 'Christmas'));
    expect(worn()).toBe('./theme.css?name=christmas');
  });

  it('says so when the folder cannot be read, and keeps the built-in look as a choice', async () => {
    service('', {}, () => json({ error: 'The themes folder /home/night/config/themes cannot be read. Check that NightAgent may open it.' }, 500));
    const { group } = await appearance();
    expect(await screen.findByRole('status')).toHaveTextContent('The themes could not be listed. The themes folder /home/night/config/themes cannot be read. Check that NightAgent may open it.');
    expect(within(group).getAllByRole('radio')).toHaveLength(1);
  });

  it('cannot be changed while a variable sets it', async () => {
    service('cyber', { 'ui.theme': 'NIGHTAGENT_UI_THEME' });
    const { group } = await appearance();
    await waitFor(() => expect(radio(group, 'Cyber').checked).toBe(true));
    expect(within(group).getAllByRole('radio').every((item) => (item as HTMLInputElement).disabled)).toBe(true);
    expect(screen.getByText('NIGHTAGENT_UI_THEME')).toBeInTheDocument();
  });
});
