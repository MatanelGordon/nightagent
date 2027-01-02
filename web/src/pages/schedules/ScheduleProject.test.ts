import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { project } from '../projects/project-test-data';
import { browseView } from '../settings/folders/folder-test-data';
import EditSchedulePage from './EditSchedulePage.svelte';
import NewSchedulePage from './NewSchedulePage.svelte';

const capabilities = { enabled: true, scripts_enabled: true, service_timezone: 'UTC', default_time: '09:00', scan_issues: [] };
const json = (body: unknown, status = 200, headers: Record<string, string> = {}) => Response.json(body, { status, headers });
const settings = { version: 1, name: 'Review', enabled: true, timezone: 'UTC', schedule: { type: 'daily', at: '09:00' } };
const shop = project('shop', 'Web shop', '/srv/shop');

let stored: { prompt: string; etag: string };
let projects: unknown[];

function puts() { return vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT'); }
function saved() { return JSON.parse(String(puts().at(-1)?.[1]?.body)); }

beforeEach(() => {
  stored = { prompt: 'Work', etag: '"1"' };
  projects = [shop];
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.includes('/api/schedules?')) return json({ capabilities, items: [], next_cursor: '' });
    if (url.endsWith('/api/schedules/preview')) return json({ occurrences: [], warnings: [] });
    if (url.endsWith('/api/fs/dirs') && init?.method === 'POST') return json({ path: '/srv/fresh' }, 201);
    if (url.includes('/api/fs/dirs')) return json(browseView('/srv', ['shop']));
    if (url.endsWith('/api/projects')) return json({ items: projects, managed_root: '' });
    if (url.endsWith('/api/schedules/review') && init?.method === 'PUT') return json({}, 200);
    if (url.endsWith('/api/schedules/review')) return json({ id: 'review', prompt: stored.prompt, settings }, 200, { ETag: stored.etag });
    return json({}, init?.method === 'POST' ? 201 : 200);
  }));
});
afterEach(() => vi.unstubAllGlobals());

async function editor(prompt: string) {
  stored.prompt = prompt;
  location.hash = '#schedules/review/edit';
  render(EditSchedulePage);
  const field = (await screen.findByLabelText('Prompt')) as HTMLTextAreaElement;
  await screen.findByRole('option', { name: /Web shop/ });
  return field;
}
const picker = () => screen.getByLabelText('Where it works') as HTMLSelectElement;
const save = async () => { await userEvent.setup().click(screen.getByRole('button', { name: 'Save' })); await waitFor(() => expect(puts().length).toBeGreaterThan(0)); return saved(); };

describe('the project of a schedule', () => {
  it('says that the project has just gone, and not that the schedule changed', async () => {
    const user = userEvent.setup();
    await editor('Work');
    await user.selectOptions(picker(), 'Web shop');
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => init?.method === 'PUT'
      ? json({ error: 'The project shop has just gone: it was removed. Nothing was saved.', code: 'not_ready' }, 409) : normal(input, init));
    await save();
    expect(await screen.findByText(/The project shop has just gone: it was removed/)).toBeVisible();
    expect(screen.queryByText('This schedule changed while you were editing')).toBeNull();
  });

  it('does not save the schedule when the sheet of a new project makes a folder', async () => {
    const user = userEvent.setup();
    await editor('Work');
    await user.click(screen.getByRole('button', { name: 'New project…' }));
    await user.click(await screen.findByRole('button', { name: 'Choose…' }));
    await user.click(await screen.findByRole('button', { name: 'New folder' }));
    await user.type(screen.getByLabelText('Name of the new folder'), 'fresh');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    const sent = () => vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'POST' || init?.method === 'PUT').map(([url]) => new URL(String(url)).pathname).filter((path) => !path.endsWith('/preview'));
    await waitFor(() => expect(sent()).toContain('/api/fs/dirs'));
    await new Promise((done) => setTimeout(done, 30));
    expect(sent()).toEqual(['/api/fs/dirs']);
  });

  it('saves exactly what was typed when no project exists', async () => {
    projects = [];
    const user = userEvent.setup();
    location.hash = '#schedules/new';
    render(NewSchedulePage);
    await user.type(await screen.findByLabelText('Name'), 'Review');
    await user.type(screen.getByLabelText('Prompt'), 'Work');
    await user.click(screen.getByRole('button', { name: 'Create schedule' }));
    const post = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('/api/schedules') && init?.method === 'POST');
    expect(JSON.parse(String(post?.[1]?.body)).prompt).toBe('Work');
    expect(screen.getByText(/Markdown with optional model, max_retries, timeout, workdir, project and output_dir front matter\./)).toBeVisible();
  });

  it('writes one line when a project is picked, and nothing else changes', async () => {
    await editor('Work');
    await userEvent.setup().selectOptions(picker(), 'Web shop');
    const body = await save();
    expect(body.prompt).toBe('---\nproject: shop\n---\nWork');
    expect(body.settings).toEqual(settings);
  });

  it('keeps comments, odd spaces and CRLF of the front matter', async () => {
    const text = '---\r\n# keep me\r\nmodel:   x  \r\n---\r\nWork\r\n';
    await editor(text);
    const user = userEvent.setup();
    await user.selectOptions(picker(), 'Web shop');
    await user.selectOptions(picker(), 'None: plain folder');
    expect(picker().value).toBe('none');
    const body = await save();
    expect(body.prompt).toBe(text);
  });

  it('adds the line before the closing line with the same line ends', async () => {
    await editor('---\r\n# keep me\r\nmodel:   x  \r\n---\r\nWork\r\n');
    await userEvent.setup().selectOptions(picker(), 'Web shop');
    expect((await save()).prompt).toBe('---\r\n# keep me\r\nmodel:   x  \r\nproject: shop\r\n---\r\nWork\r\n');
  });

  it('takes the line out when None is picked', async () => {
    await editor('---\nproject: shop\n---\nWork');
    expect(picker().value).toBe('id:shop');
    await userEvent.setup().selectOptions(picker(), 'None: plain folder');
    expect((await save()).prompt).toBe('Work');
  });

  it('shows a project that is gone with its ID and a warning, and keeps it in the text', async () => {
    await editor('---\nproject: old\n---\nWork');
    expect(screen.getByRole('option', { name: 'old' })).toBeInTheDocument();
    expect(screen.getByText(/There is no project with the ID old/)).toBeVisible();
    expect((await save()).prompt).toBe('---\nproject: old\n---\nWork');
  });

  it('locks the picker when only the text can change the key', async () => {
    await editor('---\nproject:\n  - a\n---\nWork');
    expect(picker()).toBeDisabled();
    expect(screen.getByText('The front matter of this prompt names its project in a way that only the text can change. Edit it in the prompt below.')).toBeVisible();
  });

  it('clears the error of the prompt when the picker changes', async () => {
    const user = userEvent.setup();
    await editor('Work');
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => init?.method === 'PUT' ? json({ error: 'Invalid.', code: 'invalid_prompt', fields: { prompt: 'Invalid.' } }, 422) : normal(input, init));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Invalid.');
    await user.selectOptions(picker(), 'Web shop');
    expect(screen.queryByText('Invalid.')).not.toBeInTheDocument();
  });

  it('counts a pick as an edit and leaves the conflict on the field Prompt', async () => {
    const user = userEvent.setup();
    await editor('Work');
    await user.selectOptions(picker(), 'Web shop');
    expect(screen.getByRole('img', { name: 'Unsaved changes' })).toBeInTheDocument();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules/review') && init?.method === 'PUT') return json({ error: 'changed', code: 'precondition_failed' }, 412);
      return normal(input, init);
    });
    stored.prompt = 'Other';
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('group', { name: 'Prompt' })).toBeVisible();
  });
});

describe('the folder for new files of a schedule', () => {
  const select = () => screen.getByLabelText('New files go to') as HTMLSelectElement;
  const input = () => screen.getByLabelText('Folder for new files') as HTMLInputElement;

  it('writes nothing while As in Settings stays', async () => {
    await editor('Work');
    expect(select().value).toBe('settings');
    expect((await save()).prompt).toBe('Work');
  });

  it('writes an empty key for No folder', async () => {
    await editor('Work');
    await userEvent.setup().selectOptions(select(), 'No folder: no note is added');
    expect((await save()).prompt).toBe('---\noutput_dir:\n---\nWork');
  });

  it('keeps A folder of its own selected while the person types, and writes the key as typed', async () => {
    const user = userEvent.setup();
    await editor('Work');
    await user.selectOptions(select(), 'A folder of its own');
    expect(select().value).toBe('own');
    expect(input()).toHaveAttribute('placeholder', '/srv/reports');
    await user.type(input(), '/srv/r');
    expect(input().value).toBe('/srv/r');
    await user.clear(input());
    expect(select().value).toBe('own');
    await user.type(input(), '/srv/reports');
    expect((await save()).prompt).toBe('---\noutput_dir: /srv/reports\n---\nWork');
  });

  it('keeps the field when a loaded path is emptied, for the next one', async () => {
    const user = userEvent.setup();
    await editor('---\noutput_dir: /srv/old\n---\nWork');
    await user.clear(input());
    expect(select().value).toBe('own');
    await user.type(input(), '/srv/new');
    expect((await save()).prompt).toBe('---\noutput_dir: /srv/new\n---\nWork');
  });

  it('writes nothing for a folder of its own without text', async () => {
    await editor('Work');
    await userEvent.setup().selectOptions(select(), 'A folder of its own');
    expect((await save()).prompt).toBe('Work');
  });

  it('shows the three forms as they are in the text', async () => {
    await editor('---\noutput_dir: /srv/x\n---\nWork');
    expect(select().value).toBe('own');
    expect(input().value).toBe('/srv/x');
  });

  it('refuses a path that is not absolute, and Save waits', async () => {
    await editor('---\noutput_dir: reports\n---\nWork');
    const error = screen.getByText('Use a full path that starts with /.');
    expect(input()).toHaveAttribute('aria-invalid', 'true');
    expect(input()).toHaveAccessibleDescription(expect.stringContaining(error.textContent!));
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await fireEvent.input(input(), { target: { value: '/srv/reports' } });
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  });

  it('is locked when the key is unclear', async () => {
    await editor('---\noutput_dir:\n  - a\n---\nWork');
    expect(select()).toBeDisabled();
    expect(screen.getByText('The prompt writes output_dir in a way that only the text can change.')).toBeVisible();
  });

  it('is hidden with a project unless the key is there, and the picker says it has no effect', async () => {
    await editor('---\nproject: shop\n---\nWork');
    expect(screen.queryByLabelText('New files go to')).not.toBeInTheDocument();
    await fireEvent.input(screen.getByLabelText('Prompt'), { target: { value: '---\nproject: shop\noutput_dir: /srv/x\n---\nWork' } });
    expect(select()).toBeVisible();
    expect(screen.getByText(/has no effect with a project/)).toBeVisible();
  });
});
