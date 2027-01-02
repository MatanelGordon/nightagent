import { get } from 'svelte/store';
import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import { json, project } from '../../projects/project-test-data';
import ProjectPicker from './ProjectPicker.svelte';

const shop = project('shop', 'Web shop', '/srv/work/shop');
const blog = project('blog', 'Blog', '/srv/work/blog');
const list = (...items: unknown[]) => json({ items, machines: [], managed_root: '/home/night/projects', disk: null, issue: null });
const select = () => screen.getByRole('combobox', { name: 'Where it works' });
const optionNames = () => within(select()).getAllByRole('option').map((option) => option.textContent);
const lines = () => screen.getByRole('status').textContent;

function answers(...bodies: Array<Response | (() => Response)>) {
  const last = bodies.at(-1)!;
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => {
    const next = bodies.length > 1 ? bodies.shift()! : last;
    return typeof next === 'function' ? next() : next.clone();
  });
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const show = async (props: Record<string, unknown> = {}) => {
  const onpick = vi.fn();
  const view = render(ProjectPicker, { props: { onpick, ...props } });
  await waitFor(() => expect(fetch).toHaveBeenCalled());
  return { ...view, onpick };
};

beforeEach(() => vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} }));
afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.unstubAllGlobals();
});

describe('ProjectPicker', () => {
  it('offers None and New project… only while no project exists, and sends nothing', async () => {
    const fetcher = answers(list());
    const { onpick } = await show();
    expect(optionNames()).toEqual(['None: plain folder']);
    expect(screen.getByRole('button', { name: 'New project…' })).toBeEnabled();
    expect(screen.getByText('Works in the harness folder, or in the folder that the prompt names.')).toBeVisible();
    expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? 'GET'} ${new URL(String(url)).pathname}`)).toEqual(['GET /api/projects']);
    expect(onpick).not.toHaveBeenCalled();
  });

  it('lists the projects and tells two of one name apart by their IDs', async () => {
    answers(list(shop, blog, project('shop-2', 'Web shop', '/srv/other/shop')));
    await show();
    await waitFor(() => expect(optionNames()).toEqual(['None: plain folder', 'Web shop (shop)', 'Blog', 'Web shop (shop-2)']));
  });

  it('tells which project was picked', async () => {
    answers(list(shop));
    const { onpick } = await show();
    await screen.findByRole('option', { name: 'Web shop' });
    await userEvent.setup().selectOptions(select(), 'Web shop');
    expect(onpick).toHaveBeenCalledWith({ use: 'project', id: 'shop' });
  });

  it('shows the folder and the defaults of the chosen project', async () => {
    answers(list({ ...shop, defaults: { model: 'fast', timeout: '30m', max_retries: 2, extra_args: [] } }));
    await show({ value: { use: 'project', id: 'shop' } });
    expect(await screen.findByText('/srv/work/shop')).toBeVisible();
    expect(screen.getByText(/^Its defaults: .*fast.*30m.*2/)).toBeVisible();
    expect(select()).toHaveValue('id:shop');
  });

  it('does not offer a project that is being made or was not made', async () => {
    answers(list(shop, { ...blog, state: 'creating' }, { ...project('old', 'Old', '/srv/old'), state: 'failed' }));
    await show();
    await screen.findByRole('option', { name: 'Web shop' });
    expect(optionNames()).toEqual(['None: plain folder', 'Web shop']);
  });

  it('keeps a chosen project that is gone after a reload and says so', async () => {
    const fetcher = answers(list(shop), list(blog));
    const { component } = await show({ value: { use: 'project', id: 'shop' } });
    await screen.findByRole('option', { name: 'Web shop' });
    await (component as unknown as { reload: () => Promise<void> }).reload();
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('There is no project with the ID shop. A prompt that works there fails.'));
    expect(select()).toHaveValue('id:shop');
    expect(optionNames()).toEqual(['None: plain folder', 'shop', 'Blog']);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('warns about an ID of the text that no project has', async () => {
    answers(list(shop));
    await show({ own: { id: 'ghost', from: 'prompt' } });
    await waitFor(() => expect(lines()).toContain('There is no project with the ID ghost. A prompt that works there fails.'));
    expect(optionNames()[0]).toBe('As the prompt says: ghost');
  });

  it('names the project of the text and of an old run', async () => {
    answers(list(shop));
    const { rerender } = await show({ own: { id: 'shop', from: 'prompt' } });
    await waitFor(() => expect(optionNames()).toContain('As the prompt says: Web shop'));
    await rerender({ own: { id: 'shop', from: 'run' } });
    expect(optionNames()).toContain('As in that run: Web shop');
    await rerender({ own: { id: null, from: 'prompt' } });
    expect(optionNames()[0]).toBe('As the prompt says');
  });

  it('warns when the folder of the project is missing, without stopping the choice', async () => {
    answers(list(project('shop', 'Web shop', '/srv/work/shop', 'missing')));
    const { onpick } = await show({ value: { use: 'project', id: 'shop' } });
    await waitFor(() => expect(lines()).toContain('The folder is missing now. If that is still so at the start, the prompt fails.'));
    expect(optionNames()).toContain('Web shop: check its folder');
    expect(onpick).not.toHaveBeenCalled();
  });

  it('says what NightAgent warned in place of its own words', async () => {
    answers(list(project('shop', 'Web shop', '/srv/work/shop', 'missing')));
    await show({ value: { use: 'project', id: 'shop' }, warnings: ['The folder of Web shop is not there now.'] });
    await waitFor(() => expect(lines()).toBe('The folder of Web shop is not there now.'));
  });

  it('notes that output_dir has no effect, only with a project', async () => {
    answers(list(shop));
    const { rerender } = await show({ value: { use: 'project', id: 'shop' }, outputDir: true });
    expect(await screen.findByText(/has no effect with a project/)).toBeVisible();
    await rerender({ outputDir: false });
    expect(screen.queryByText(/has no effect with a project/)).toBeNull();
    await rerender({ outputDir: true, value: { use: 'none' } });
    expect(screen.queryByText(/has no effect with a project/)).toBeNull();
  });

  it('says that the list cannot be read and reads it again on Try again', async () => {
    const fetcher = answers(json({ error: 'down', code: 'x' }, 500), list(shop));
    await show();
    expect(await screen.findByRole('alert')).toHaveTextContent('The projects could not be read.');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    await screen.findByRole('option', { name: 'Web shop' });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('is locked with its reason', async () => {
    answers(list(shop));
    await show({ locked: 'Another prompt decides.' });
    expect(select()).toBeDisabled();
    expect(screen.getByRole('button', { name: 'New project…' })).toBeDisabled();
    expect(screen.getByText('Another prompt decides.')).toBeVisible();
  });

  it('makes a project from New project… and picks it', async () => {
    const user = userEvent.setup();
    const fetcher = answers(list(), json(shop, 201), list(shop));
    const { onpick } = await show();
    await user.click(screen.getByRole('button', { name: 'New project…' }));
    await user.type(await screen.findByRole('textbox', { name: 'Folder' }), '/srv/work/shop');
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Web shop');
    await user.click(screen.getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(onpick).toHaveBeenCalledWith({ use: 'project', id: 'shop' }));
    expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? 'GET'} ${new URL(String(url)).pathname}`)).toEqual(['GET /api/projects', 'POST /api/projects', 'GET /api/projects']);
    expect(get(notices).map((notice) => notice.text)).toContain('Web shop was added.');
  });
});
