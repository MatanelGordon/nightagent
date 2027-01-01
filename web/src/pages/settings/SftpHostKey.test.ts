import { cleanup, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import SftpHostKey from './SftpHostKey.svelte';
import { FINGERPRINT, HOST_KEY, hostKeyAnswer, json } from './source-test-data';

const user = userEvent.setup();
let fetcher: ReturnType<typeof vi.fn>;
let onuse: ReturnType<typeof vi.fn<(hostKey: string) => void>>;

beforeEach(() => {
  fetcher = vi.fn(async () => json(hostKeyAnswer()));
  onuse = vi.fn<(hostKey: string) => void>();
  vi.stubGlobal('fetch', fetcher);
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const draw = (props: Record<string, unknown> = {}) => render(SftpHostKey, { host: 'sftp.example.com', port: 22, current: '', onuse, ...props });
const fetchKey = () => user.click(screen.getByRole('button', { name: 'Fetch host key' }));
const sent = () => fetcher.mock.calls.map(([url, init]) => ({ path: new URL(String(url)).pathname, method: init?.method, body: JSON.parse(String(init?.body)) }));
const live = () => document.querySelector<HTMLElement>('[aria-live="polite"]')!;

describe('the host key of an SFTP server', () => {
  it('is not fetched when the form opens or the host changes', async () => {
    const view = draw();
    await view.rerender({ host: 'other.example.com' });
    await view.rerender({ port: 2222 });
    expect(fetcher).not.toHaveBeenCalled();
    expect(onuse).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
  });

  it('is fetched by the button, shown with its type and fingerprint, and used only after a click', async () => {
    draw({ host: ' sftp.example.com ', port: '' });
    await fetchKey();
    expect(sent()).toEqual([{ path: '/api/sources/host-key', method: 'POST', body: { host: 'sftp.example.com', port: 22 } }]);
    await waitFor(() => expect(live()).toHaveTextContent(FINGERPRINT));
    expect(live()).toHaveTextContent('ssh-ed25519');
    expect(live()).toHaveTextContent(/Compare this fingerprint with the one the server’s administrator gives you/);
    expect(onuse).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Use this host key' }));
    expect(onuse).toHaveBeenCalledTimes(1);
    expect(onuse).toHaveBeenCalledWith(HOST_KEY);
    expect(live()).toHaveTextContent('Test the connection, then save.');
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
  });

  it('forgets a fetched key that was not used when the host or the port changes', async () => {
    const view = draw();
    await fetchKey();
    await screen.findByRole('button', { name: 'Use this host key' });
    await view.rerender({ host: 'other.example.com' });
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
    expect(live()).not.toHaveTextContent(FINGERPRINT);
    await view.rerender({ host: 'sftp.example.com' });
    await fetchKey();
    await screen.findByRole('button', { name: 'Use this host key' });
    await view.rerender({ port: 2222 });
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
    expect(onuse).not.toHaveBeenCalled();
  });

  it('drops an answer that arrives after the host changed', async () => {
    let answer: (response: Response) => void = () => undefined;
    fetcher.mockImplementationOnce(() => new Promise<Response>((resolve) => { answer = resolve; }));
    const view = draw();
    await fetchKey();
    await view.rerender({ host: 'other.example.com' });
    answer(json(hostKeyAnswer()));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Fetch host key' })).toHaveAttribute('aria-disabled', 'false'));
    expect(live()).toHaveTextContent('');
  });

  it.each([
    [400, 'host must be a name or an address', 'host must be a name or an address.'],
    [429, 'another host key is being fetched', 'another host key is being fetched.'],
    [502, 'the server did not answer as an SSH server', 'the server did not answer as an SSH server.'],
    [504, 'the server did not answer in time', 'the server did not answer in time.']
  ])('shows the refusal %i as text', async (status, error, shown) => {
    fetcher.mockImplementationOnce(async () => json({ error, code: 'refused' }, status));
    draw();
    await fetchKey();
    const text = await screen.findByText(shown);
    expect(text).toHaveClass('text-bad');
    expect(live()).toContainElement(text);
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
    expect(onuse).not.toHaveBeenCalled();
  });

  it('has words of its own for a refusal without text', async () => {
    fetcher.mockImplementationOnce(async () => new Response('', { status: 504 }));
    draw();
    await fetchKey();
    expect(await screen.findByText('The server did not answer in time.')).toHaveClass('text-bad');
  });

  it('asks for the host and a port that can be one before it asks the service', async () => {
    const view = draw({ host: '  ' });
    await fetchKey();
    expect(screen.getByText('Enter the host first.')).toHaveClass('text-bad');
    await view.rerender({ host: 'sftp.example.com', port: 70000 });
    await fetchKey();
    expect(screen.getByText('Use a port from 1 to 65535.')).toHaveClass('text-bad');
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('refuses an answer without a key or a SHA256 fingerprint', async () => {
    fetcher.mockImplementationOnce(async () => json({ ...hostKeyAnswer(), fingerprint: 'MD5:00:11' }));
    draw();
    await fetchKey();
    expect(await screen.findByText('The service gave no host key.')).toHaveClass('text-bad');
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
  });

  it('says so when the fetched key is the one in the form', async () => {
    draw({ current: HOST_KEY });
    await fetchKey();
    expect(await screen.findByText('This is the host key that is in the form.')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Use this host key' })).toBeNull();
  });
});
