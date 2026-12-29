import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import ModelsSettings from './ModelsSettings.svelte';
import { MASK, json, lab, modelService, night } from './model-test-data';

let server: ReturnType<typeof modelService>;
const user = userEvent.setup();

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  server = modelService();
  vi.stubGlobal('fetch', server.fetcher);
});
afterEach(() => vi.unstubAllGlobals());

async function editLab() {
  render(ModelsSettings);
  await user.click(await screen.findByRole('button', { name: 'Edit Lab' }));
  return screen.getByRole('dialog', { name: 'Edit Lab' });
}

describe('the model sheet', () => {
  it('requires a successful test for a changed connection, then sends its test ID', async () => {
    const sheet = await editLab();
    const model = within(sheet).getByRole('textbox', { name: 'Model ID' });
    await user.clear(model);
    await user.type(model, 'vendor/new');
    expect(within(sheet).getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.click(within(sheet).getByRole('button', { name: 'Test connection' }));
    await waitFor(() => expect(server.state.requests.some((request) => request.path === 'models/test')).toBe(true));
    expect(await within(sheet).findByText(/The model answered successfully/)).toBeVisible();
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(server.state.requests.find((request) => request.method === 'PUT')?.body).toMatchObject({ test_id: 'model-pass' }));
  });

  it('asks before it drops what was typed, and marks Discard as the dangerous answer', async () => {
    const sheet = await editLab();
    await user.type(within(sheet).getByRole('textbox', { name: 'Model ID' }), 'x');
    await user.click(within(sheet).getByRole('button', { name: 'Close' }));
    const dialog = screen.getByRole('alertdialog', { name: 'Discard what you typed?' });
    expect(within(dialog).getByRole('button', { name: 'Keep editing' })).toHaveFocus();
    expect(within(dialog).getByRole('button', { name: 'Discard' })).toHaveClass('btn-danger');
  });

  it('keeps masked secrets and shows Set by only for fields locked by the environment', async () => {
    server.state.list.items = [
      { ...lab, environment: { url: 'NIGHTAGENT_MODEL_LAB_URL' } },
      { ...night, environment: { uses: 'VLLM_URL' } }
    ];
    const sheet = await editLab();
    const url = within(sheet).getByRole('textbox', { name: 'URL' });
    expect(url).toBeDisabled();
    expect(url).toHaveAccessibleDescription('Set by NIGHTAGENT_MODEL_LAB_URL');
    expect(url.closest('[data-field]')).toHaveTextContent('Set by NIGHTAGENT_MODEL_LAB_URL');
    expect(within(sheet).getByText(MASK)).toBeVisible();
    expect(within(sheet).getByRole('button', { name: 'Replace Token' })).toBeVisible();
    expect(within(sheet).queryByText(/Set by.*TOKEN/i)).toBeNull();
    const report = within(sheet).getByRole('checkbox', { name: /Report generation/ });
    expect(report).toHaveAccessibleName('Report generation');
    expect(report).toHaveAccessibleDescription('Set by VLLM_URL');
    expect(report).toBeDisabled();
    expect(document.getElementById(report.getAttribute('aria-describedby')!)).toHaveTextContent('Set by VLLM_URL');
  });

  it('adds a tested model with the current revision', async () => {
    render(ModelsSettings);
    await user.click(await screen.findByRole('button', { name: 'Add model' }));
    const sheet = screen.getByRole('dialog', { name: 'Add model' });
    await user.type(within(sheet).getByRole('textbox', { name: 'Name' }), 'Backup');
    await user.type(within(sheet).getByRole('textbox', { name: 'URL' }), 'https://models.example/v1');
    await user.type(within(sheet).getByRole('textbox', { name: 'Model ID' }), 'vendor/backup');
    await user.click(within(sheet).getByRole('button', { name: 'Test connection' }));
    await user.click(await within(sheet).findByRole('button', { name: 'Add model' }));
    await waitFor(() => expect(server.state.requests.find((request) => request.method === 'POST' && request.path === 'models')).toMatchObject({
      etag: '"models-one"', body: { id: 'backup', test_id: 'model-pass' }
    }));
    expect(await screen.findByText('Backup')).toBeVisible();
  });

  it('keeps numeric text intact, restores defaults on empty, and sends numbers', async () => {
    const sheet = await editLab();
    await user.click(within(sheet).getByText('Limits'));
    const temperature = within(sheet).getByRole('spinbutton', { name: 'Temperature' });
    await user.clear(temperature);
    await user.type(temperature, '0.5');
    expect(temperature).toHaveValue(0.5);
    const context = within(sheet).getByRole('spinbutton', { name: 'Context window' });
    await user.clear(context);
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(server.state.requests.find((request) => request.method === 'PUT')?.body).toMatchObject({
      fields: { temperature: 0.5, context_window: 64000 }
    }));
  });

  it('does not count restored numeric text as a change', async () => {
    const sheet = await editLab();
    await user.click(within(sheet).getByText('Limits'));
    const save = within(sheet).getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled();
    const temperature = within(sheet).getByRole('spinbutton', { name: 'Temperature' });
    await user.clear(temperature);
    await user.type(temperature, '0.4');
    expect(save).toBeDisabled();
    expect(within(sheet).getByText('No changes')).toBeVisible();
  });

  it('keeps a typed draft over an edited model and a use moved elsewhere, then retries with the new revision', async () => {
    const remote = { ...lab, id: 'remote', name: 'Remote', uses: ['logs'] };
    server.state.once['PUT models/lab'] = [() => {
      server.state.list = {
        ...server.state.list, etag: '"models-two"',
        items: [{ ...night, name: 'Night elsewhere', uses: ['report'] }, { ...lab, name: 'Lab elsewhere' }, remote]
      };
      return json({ error: 'The models changed elsewhere.', code: 'revision_changed' }, 412);
    }];
    const sheet = await editLab();
    const name = within(sheet).getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'My Lab');
    await user.click(within(sheet).getByRole('checkbox', { name: 'Activity inquiry' }));
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    expect(await within(sheet).findByRole('alert')).toHaveTextContent(/models changed elsewhere.*still here/i);
    await user.click(within(sheet).getByRole('button', { name: 'Reload and keep my changes' }));

    expect(name).toHaveValue('My Lab');
    expect(await within(sheet).findByRole('status')).toHaveTextContent(/Lab is now Lab elsewhere.*Different: Name/i);
    expect(within(sheet).getByText('Moves Activity inquiry from Remote.')).toBeVisible();
    expect(screen.getByText('Night elsewhere')).toBeVisible();
    expect(screen.getByText('Remote')).toBeVisible();
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(server.state.requests.filter((request) => request.method === 'PUT').at(-1)).toMatchObject({
      etag: '"models-two"', body: { name: 'My Lab', uses: ['logs'] }
    }));
  });

  it('keeps the draft but cannot overwrite a model removed elsewhere', async () => {
    server.state.once['PUT models/lab'] = [() => {
      server.state.list = { ...server.state.list, etag: '"models-two"', items: [{ ...night }] };
      return json({ error: 'If-Match is required.', code: 'precondition_required' }, 428);
    }];
    const sheet = await editLab();
    const name = within(sheet).getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'My Lab');
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    await user.click(await within(sheet).findByRole('button', { name: 'Reload and keep my changes' }));

    expect(await within(sheet).findByRole('alert')).toHaveTextContent(/removed elsewhere.*can no longer be saved.*still here/i);
    expect(name).toHaveValue('My Lab');
    expect(within(sheet).getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Edit Lab' })).toBeNull();
  });

  it('removes a model with the current revision', async () => {
    const sheet = await editLab();
    await user.click(within(sheet).getByRole('button', { name: 'Remove this model…' }));
    await user.click(within(screen.getByRole('alertdialog', { name: 'Remove Lab?' })).getByRole('button', { name: 'Remove model' }));
    await waitFor(() => expect(server.state.requests.find((request) => request.method === 'DELETE')).toMatchObject({ path: 'models/lab', etag: '"models-one"' }));
    expect(screen.queryByText('Lab')).toBeNull();
  });

  it('reads an unrelated model change after a remove conflict and confirms with the new revision', async () => {
    server.state.once['DELETE models/lab'] = [() => {
      server.state.list = { ...server.state.list, etag: '"models-two"', items: [{ ...night, name: 'Night elsewhere' }, lab] };
      return json({ error: 'If-Match is required.', code: 'precondition_required' }, 428);
    }];
    const sheet = await editLab();
    await user.click(within(sheet).getByRole('button', { name: 'Remove this model…' }));
    const confirmation = screen.getByRole('alertdialog', { name: 'Remove Lab?' });
    await user.click(within(confirmation).getByRole('button', { name: 'Remove model' }));

    expect(await within(confirmation).findByRole('alert')).toHaveTextContent(/models changed elsewhere.*Lab itself is as before.*confirm/i);
    expect(screen.getByText('Night elsewhere')).toBeVisible();
    await user.click(within(confirmation).getByRole('button', { name: 'Remove model' }));
    await waitFor(() => expect(server.state.requests.filter((request) => request.method === 'DELETE').at(-1)?.etag).toBe('"models-two"'));
    expect(screen.queryByRole('alertdialog', { name: 'Remove Lab?' })).toBeNull();
  });

  it('closes a remove confirmation when the model was already removed elsewhere', async () => {
    server.state.once['DELETE models/lab'] = [() => {
      server.state.list = { ...server.state.list, etag: '"models-two"', items: [{ ...night }] };
      return json({ error: 'The models changed elsewhere.', code: 'revision_changed' }, 412);
    }];
    const sheet = await editLab();
    await user.click(within(sheet).getByRole('button', { name: 'Remove this model…' }));
    await user.click(within(screen.getByRole('alertdialog', { name: 'Remove Lab?' })).getByRole('button', { name: 'Remove model' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'success', text: 'Lab was already removed.' })
    ]));
    expect(screen.queryByRole('button', { name: 'Edit Lab' })).toBeNull();
  });

  it('keeps action errors inside the open sheet and can remove a model', async () => {
    const sheet = await editLab();
    server.fetcher = async (input, init) => init?.method === 'DELETE'
      ? new Response(JSON.stringify({ error: 'The model is locked.', code: 'locked_by_environment' }), { status: 409, headers: { 'Content-Type': 'application/json' } })
      : modelService().fetcher(input, init);
    vi.stubGlobal('fetch', server.fetcher);
    await user.click(within(sheet).getByRole('button', { name: 'Remove this model…' }));
    const confirmation = screen.getByRole('alertdialog', { name: 'Remove Lab?' });
    await user.click(within(confirmation).getByRole('button', { name: 'Remove model' }));
    expect(await within(confirmation).findByRole('alert')).toHaveTextContent('The model is locked');
    expect(sheet).toBeVisible();
  });

  it('disables removal when the environment owns the model', async () => {
    server.state.list.items = [{ ...lab, environment: { model: 'NIGHTAGENT_MODEL_LAB_MODEL' } }, night];
    const sheet = await editLab();
    const remove = within(sheet).getByRole('button', { name: 'Remove this model…' });
    expect(remove).toBeDisabled();
    expect(remove.parentElement).toHaveTextContent('Set by NIGHTAGENT_MODEL_LAB_MODEL');
  });
});
