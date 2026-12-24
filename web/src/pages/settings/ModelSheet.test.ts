import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import ModelsSettings from './ModelsSettings.svelte';
import { MASK, lab, modelService, night } from './model-test-data';

let server: ReturnType<typeof modelService>;
const user = userEvent.setup();

beforeEach(() => {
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
    expect(report).toBeDisabled();
    expect(report.closest('label')).toHaveTextContent('Set by VLLM_URL');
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

  it('removes a model with the current revision', async () => {
    const sheet = await editLab();
    await user.click(within(sheet).getByRole('button', { name: 'Remove this model…' }));
    await user.click(within(screen.getByRole('alertdialog', { name: 'Remove Lab?' })).getByRole('button', { name: 'Remove model' }));
    await waitFor(() => expect(server.state.requests.find((request) => request.method === 'DELETE')).toMatchObject({ path: 'models/lab', etag: '"models-one"' }));
    expect(screen.queryByText('Lab')).toBeNull();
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
});
