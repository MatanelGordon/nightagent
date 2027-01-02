import { render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import ByPrompt from './ByPrompt.svelte';
import { detail, json, kept, list } from './fixtures';

const shop = { id: 'shop', name: 'Web shop', machine: '', path: '/work/shop' };

function stub(project: unknown, extra = {}) {
  const calls = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input));
    if (url.pathname.endsWith('/api/history')) return json(list([{ ...kept[0], ...(project ? { project } : {}) }, kept[1]]));
    if (url.pathname.endsWith(`/api/history/${kept[0].run}/${kept[0].step}`)) return json({ ...detail(), ...(project ? { project } : {}), ...extra });
    return json({ items: [] });
  });
  vi.stubGlobal('fetch', calls);
  return calls;
}

describe('By prompt with projects', () => {
  beforeEach(() => { location.hash = '#runs/prompts'; });
  afterEach(() => vi.unstubAllGlobals());

  it('shows the chip under the title, only for a prompt with a project', async () => {
    const calls = stub(shop);
    render(ByPrompt);
    const first = (await screen.findByText(kept[0].step)).closest('tr')!;
    expect(first.querySelector('[data-project-chip]')).toHaveTextContent('Project Web shop');
    const second = screen.getByText(kept[1].step).closest('tr')!;
    expect(second.querySelector('[data-project-chip]')).toBeNull();
    expect(calls.mock.calls.some(([url]) => String(url).includes('/api/projects'))).toBe(false);
  });

  it('links the recorded name in the details', async () => {
    stub(shop);
    render(ByPrompt, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    const link = await within(dialog).findByRole('link', { name: 'Web shop' });
    expect(link).toHaveAttribute('href', '#project/shop');
    expect(link.className).toMatch(/max-tab:min-h-11/);
    expect(within(dialog).getByText('Project').tagName).toBe('DT');
  });

  it('shows the ID as text when the project was unknown', async () => {
    stub({ ...shop, name: '' });
    render(ByPrompt, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    const term = await within(dialog).findByText('Project');
    expect(term.nextElementSibling).toHaveTextContent('shop');
    expect(within(term.nextElementSibling as HTMLElement).queryByRole('link')).toBeNull();
  });

  it('says why a project could not be used', async () => {
    stub({ ...shop, problem: 'The folder is gone.' });
    render(ByPrompt, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    expect(await within(dialog).findByText('Could not be used: The folder is gone.')).toBeVisible();
  });

  it('has no Project row without a project', async () => {
    stub(undefined);
    render(ByPrompt, { props: { params: { run: kept[0].run, step: kept[0].step } } });
    const dialog = await screen.findByRole('dialog', { name: kept[0].step });
    await waitFor(() => expect(within(dialog).getByText('Original prompt')).toBeVisible());
    expect(within(dialog).queryByText('Project')).toBeNull();
  });
});
