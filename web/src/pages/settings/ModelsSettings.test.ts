import { get } from 'svelte/store';
import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import ModelsSettings from './ModelsSettings.svelte';
import { lab, modelService, night } from './model-test-data';

let server: ReturnType<typeof modelService>;

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  server = modelService();
  vi.stubGlobal('fetch', server.fetcher);
});
afterEach(() => vi.unstubAllGlobals());

describe('LLM models settings', () => {
  it('lists identity, endpoint, model ID and uses, and explains unassigned uses', async () => {
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    render(ModelsSettings);
    const list = await screen.findByRole('list', { name: 'LLM models' });
    expect(within(list).getByText('Night Qwen')).toBeVisible();
    expect(within(list).getByText('night-qwen')).toBeVisible();
    expect(within(list).getByText('qwen/qwen3')).toBeVisible();
    expect(within(list).getByText(/vllm\.example:8000/)).toBeVisible();
    expect(within(list).getByText('Used for: Report generation')).toBeVisible();
    expect(screen.getByText('No model is used for Logs inquiry. Ask is off.')).toBeVisible();
  });

  it('says which use moves before save and names the move in the notice after save', async () => {
    const user = userEvent.setup();
    render(ModelsSettings);
    await user.click(await screen.findByRole('button', { name: 'Edit Lab' }));
    const sheet = screen.getByRole('dialog', { name: 'Edit Lab' });
    await user.click(within(sheet).getByRole('checkbox', { name: 'Report generation' }));
    expect(within(sheet).getByText('Moves Report generation from Night Qwen.')).toBeVisible();
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Edit Lab' })).toBeNull());
    expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'success', text: 'Lab was saved. Moves Report generation from Night Qwen.' })
    ]));
    expect(server.state.requests.find((request) => request.method === 'PUT')).toMatchObject({ path: 'models/lab', etag: '"models-one"' });
  });

  it('reports both consequences when no model has either use', async () => {
    server.state.list.items = [{ ...lab, uses: [] }];
    render(ModelsSettings);
    expect(await screen.findByText('No model is used for Report generation. No reports are made.')).toBeVisible();
    expect(screen.getByText('No model is used for Logs inquiry. Ask is off.')).toBeVisible();
  });
});
