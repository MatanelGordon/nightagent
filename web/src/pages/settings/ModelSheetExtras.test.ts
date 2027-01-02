import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import ModelsSettings from './ModelsSettings.svelte';
import { MASK, json, lab, modelService } from './model-test-data';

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
const open = async (sheet: HTMLElement) => { await user.click(within(sheet).getByText(/^Advanced/)); };
const put = () => server.state.requests.find((request) => request.method === 'PUT')?.body as { fields: Record<string, unknown>; test_id?: string };

describe('the Advanced part of the model sheet', () => {
  it('is closed, takes both fields out of Limits and says what is set', async () => {
    server.state.list.items = [{ ...lab, fields: { ...lab.fields, extra_headers: { 'X-Gateway-Key': MASK, 'X-Tenant': MASK }, extra_body: '{"top_k": 20}' } }];
    const sheet = await editLab();
    const details = within(sheet).getByText('Advanced · 2 headers, extra body').closest('details')!;
    expect(details).not.toHaveAttribute('open');
    const limits = within(sheet).getByText('Limits').closest('details')!;
    expect(within(limits).queryByText('Extra headers')).toBeNull();
    expect(within(limits).queryByText(/Extra body/)).toBeNull();
    expect(within(details).getByText('Extra headers')).toBeInTheDocument();
  });

  it('adds a header with the focus in its name, and sends only what was typed', async () => {
    const sheet = await editLab();
    await open(sheet);
    await user.click(within(sheet).getByRole('button', { name: 'Add a header' }));
    const name = within(sheet).getByRole('textbox', { name: 'Name of header 1' });
    expect(name).toHaveFocus();
    await user.type(name, 'X-Gateway-Key');
    const value = within(sheet).getByLabelText('Value of X-Gateway-Key');
    expect(value).toHaveAttribute('type', 'password');
    await user.type(value, 'abc');
    await user.click(within(sheet).getByRole('button', { name: 'Show the value of X-Gateway-Key' }));
    expect(value).toHaveAttribute('type', 'text');
    expect(within(sheet).getByText('Advanced · 1 header')).toBeVisible();
    await user.click(within(sheet).getByRole('button', { name: 'Test connection' }));
    await user.click(await within(sheet).findByRole('button', { name: 'Save' }));
    await waitFor(() => expect(put()).toBeTruthy());
    expect(put().fields.extra_headers).toEqual({ 'X-Gateway-Key': 'abc' });
    expect(put().test_id).toBe('model-pass');
  });

  it('shows a saved header as set, and Replace offers to keep the old one', async () => {
    server.state.list.items = [{ ...lab, fields: { ...lab.fields, extra_headers: { 'X-Gateway-Key': MASK } } }];
    const sheet = await editLab();
    await open(sheet);
    expect(within(sheet).getByText('X-Gateway-Key')).toBeVisible();
    expect(within(sheet).queryByLabelText('Name of header 1')).toBeNull();
    await user.click(within(sheet).getByRole('button', { name: 'Replace X-Gateway-Key' }));
    const value = within(sheet).getByLabelText('Value of X-Gateway-Key');
    expect(value).toHaveFocus();
    expect(within(sheet).getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.type(value, 'new');
    expect(within(sheet).getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(within(sheet).getByText('Test the connection to save')).toBeVisible();
    await user.click(within(sheet).getByRole('button', { name: 'Keep the old value of X-Gateway-Key' }));
    expect(within(sheet).getByText('No changes')).toBeVisible();
  });

  it('removes a row and moves the focus to a neighbour', async () => {
    server.state.list.items = [{ ...lab, fields: { ...lab.fields, extra_headers: { 'X-A': MASK, 'X-B': MASK } } }];
    const sheet = await editLab();
    await open(sheet);
    await user.click(within(sheet).getByRole('button', { name: 'Remove X-A' }));
    expect(within(sheet).getByRole('button', { name: 'Remove X-B' })).toHaveFocus();
    await user.click(within(sheet).getByRole('button', { name: 'Remove X-B' }));
    expect(within(sheet).getByRole('button', { name: 'Add a header' })).toHaveFocus();
  });

  it('opens by itself and names the problem when a header is refused before the test', async () => {
    const sheet = await editLab();
    await open(sheet);
    await user.click(within(sheet).getByRole('button', { name: 'Add a header' }));
    await user.type(within(sheet).getByRole('textbox', { name: 'Name of header 1' }), 'Host');
    await user.click(within(sheet).getByText(/^Advanced/));
    await user.click(within(sheet).getByRole('button', { name: 'Test connection' }));
    expect(within(sheet).getByText('Advanced · 1 header').closest('details')).toHaveAttribute('open');
    expect(await within(sheet).findByText('Host is set by NightAgent and cannot be changed.')).toBeVisible();
    expect(server.state.requests.some((request) => request.path === 'models/test')).toBe(false);
  });

  it('checks the body while typing and sends it as typed', async () => {
    const sheet = await editLab();
    await open(sheet);
    const body = within(sheet).getByRole('textbox', { name: /Extra body/ });
    expect(body).toHaveAttribute('spellcheck', 'false');
    await user.click(body);
    await user.paste('{"model": "x"}');
    expect(within(sheet).getByText('NightAgent needs model for itself, so it cannot be in the extra body.')).toBeVisible();
    await user.clear(body);
    await user.paste('{"top_k": 20, "big": 12345678901234567890}');
    expect(within(sheet).queryByText(/cannot be in the extra body/)).toBeNull();
    await user.click(within(sheet).getByRole('button', { name: 'Test connection' }));
    await user.click(await within(sheet).findByRole('button', { name: 'Save' }));
    await waitFor(() => expect(put()).toBeTruthy());
    expect(put().fields.extra_body).toBe('{"top_k": 20, "big": 12345678901234567890}');
  });

  it('shows the refusal of the service on the headers', async () => {
    server.state.list.items = [{ ...lab, fields: { ...lab.fields, extra_headers: { 'X-A': MASK } } }];
    server.state.once['PUT models/lab'] = [() => json({ error: 'models.lab.extra_headers: enter the value of X-A', code: 'invalid' }, 400)];
    const sheet = await editLab();
    await open(sheet);
    await user.click(within(sheet).getByRole('checkbox', { name: 'Activity inquiry' }));
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    expect(await within(sheet).findByText('Extra headers: enter the value of X-A.')).toBeVisible();
  });

  it('asks again for masked headers when the place they go to has changed', async () => {
    server.state.list.items = [{ ...lab, fields: { ...lab.fields, extra_headers: { 'X-A': MASK } } }];
    server.state.once['PUT models/lab'] = [() => json({ error: 'The URL changed', code: 'credentials_required' }, 400)];
    const sheet = await editLab();
    await user.click(within(sheet).getByRole('checkbox', { name: 'Activity inquiry' }));
    await user.click(within(sheet).getByRole('button', { name: 'Save' }));
    expect(await within(sheet).findAllByText('Enter it again: the place it is sent to has changed.')).toHaveLength(2);
    expect(within(sheet).getByText(/^Advanced/).closest('details')).toHaveAttribute('open');
  });

  it('shows only the names of headers that the environment sets, and no inputs', async () => {
    server.state.list.items = [{ ...lab, fields: { ...lab.fields, extra_headers: { 'X-A': MASK }, extra_body: '{"top_k": 1}' }, environment: { extra_headers: 'NIGHTAGENT_MODEL_LAB_EXTRA_HEADERS', extra_body: 'NIGHTAGENT_MODEL_LAB_EXTRA_BODY' } }];
    const sheet = await editLab();
    await open(sheet);
    expect(sheet.querySelector('[data-field="extra_headers"]')).toHaveTextContent('Set by NIGHTAGENT_MODEL_LAB_EXTRA_HEADERS');
    expect(sheet.querySelector('[data-field="extra_body"]')).toHaveTextContent('Set by NIGHTAGENT_MODEL_LAB_EXTRA_BODY');
    expect(within(sheet).getByText('X-A')).toBeVisible();
    expect(within(sheet).queryByRole('button', { name: 'Add a header' })).toBeNull();
    expect(within(sheet).queryByRole('textbox', { name: /Extra body/ })).toBeNull();
  });
});
