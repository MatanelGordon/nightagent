import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { APIError } from '../api';
import NoticeHost from './NoticeHost.svelte';
import { actionErrorDetail, dismiss, noticeClear, noticeLift, notices, notify, resolve } from './index';

const logUI = vi.hoisted(() => vi.fn());
vi.mock('../uilog', () => ({ logUI, installUILog: () => () => undefined }));

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  logUI.mockClear();
  vi.useRealTimers();
});

describe('notices', () => {
  it('keeps plain 4xx API reasons as detail and hides other failures', () => {
    expect(actionErrorDetail(new APIError('The prompt copies were removed.', new Response('', { status: 409 })))).toBe('The prompt copies were removed.');
    expect(actionErrorDetail(new APIError('Server internals', new Response('', { status: 500 })))).toBeUndefined();
    expect(actionErrorDetail(new APIError('   ', new Response('', { status: 400 })))).toBeUndefined();
    expect(actionErrorDetail(new Error('Network failed'))).toBeUndefined();
  });

  it('keeps four newest notices and drops the oldest non-error first', () => {
    notify({ tone: 'error', text: 'First error' });
    notify({ tone: 'info', text: 'Old information' });
    notify({ tone: 'error', text: 'Second error' });
    notify({ tone: 'success', text: 'Saved' });
    notify({ tone: 'info', text: 'Newest information' });

    expect(get(notices).map(({ text }) => text)).toEqual([
      'Newest information', 'Saved', 'Second error', 'First error'
    ]);
  });

  it('replaces a keyed notice in place and logs only changed error text', () => {
    const first = notify({ tone: 'error', text: 'Could not save', detail: 'first', key: 'save' });
    const second = notify({ tone: 'error', text: 'Could not save', detail: 'second', key: 'save' });
    const third = notify({ tone: 'error', text: 'Still could not save', key: 'save' });

    expect(second).toBe(first);
    expect(third).toBe(first);
    expect(get(notices)).toHaveLength(1);
    expect(get(notices)[0].text).toBe('Still could not save');
    expect(logUI).toHaveBeenCalledTimes(2);
    expect(logUI).toHaveBeenNthCalledWith(1, { event: 'ui.notice', message: 'Could not save' });
    expect(logUI).toHaveBeenLastCalledWith({ event: 'ui.notice', message: 'Still could not save' });
    resolve('save');
    expect(get(notices)).toEqual([]);
  });

  it('shows roles, details, links, actions, and dismiss controls', async () => {
    const action = vi.fn();
    notify({
      tone: 'error', text: 'Could not start', detail: 'Choose a prompt first.',
      link: { href: '#prompts', label: 'Open prompts' }, action: { label: 'Try again', run: action }
    });
    render(NoticeHost);

    expect(screen.getByRole('region', { name: 'Notices' })).toHaveClass(
      'fixed',
      'bottom-[calc(5rem+env(safe-area-inset-bottom))]',
      'left-4',
      'flex-col',
      'overflow-y-auto',
      'tab:bottom-4',
      'tab:left-[calc(50%+2rem)]',
      'tab:-translate-x-1/2',
      'desk:left-[calc(50%+116px)]'
    );
    // Bottom left belongs to the zoom controls of a flow: a notice never stands over them.
    expect(screen.getByRole('region', { name: 'Notices' })).not.toHaveClass('tab:left-20', 'desk:left-[248px]');
    expect(screen.getByRole('region', { name: 'Notices' })).not.toHaveClass('justify-end');
    expect(screen.getByRole('alert')).toHaveTextContent('Could not start');
    expect(screen.getByRole('alert')).toHaveTextContent('Choose a prompt first.');
    expect(screen.getByRole('link', { name: 'Open prompts' })).toHaveAttribute('href', '#prompts');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    expect(action).toHaveBeenCalledOnce();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Dismiss message' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('hides success after six active seconds and pauses on hover', async () => {
    vi.useFakeTimers();
    notify({ tone: 'success', text: 'Saved' });
    render(NoticeHost);
    const status = screen.getByRole('status');

    await vi.advanceTimersByTimeAsync(4_000);
    await fireEvent.mouseEnter(status);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(screen.getByRole('status')).toBeVisible();
    await fireEvent.mouseLeave(status);
    await vi.advanceTimersByTimeAsync(1_999);
    expect(screen.getByRole('status')).toBeVisible();
    await vi.advanceTimersByTimeAsync(1);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('pauses an expiring notice while focus is inside it', async () => {
    vi.useFakeTimers();
    notify({ tone: 'info', text: 'Working', action: { label: 'Details', run: () => undefined } });
    render(NoticeHost);
    const action = screen.getByRole('button', { name: 'Details' });

    await vi.advanceTimersByTimeAsync(5_000);
    action.focus();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(screen.getByRole('status')).toBeVisible();
    action.blur();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('dismisses only the newest notice on Escape while focus is inside the host', async () => {
    notify({ tone: 'error', text: 'Older' });
    notify({ tone: 'error', text: 'Newer' });
    render(NoticeHost);
    expect(screen.getAllByRole('alert').map((item) => item.textContent?.trim())).toEqual(['Newer', 'Older']);
    expect(screen.getAllByRole('alert')[0]).toHaveTextContent('Newer');
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.getAllByRole('alert')).toHaveLength(2);

    screen.getAllByRole('button', { name: 'Dismiss message' })[1].focus();
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.getByRole('alert')).toHaveTextContent('Older');
    expect(screen.queryByText('Newer')).not.toBeInTheDocument();
  });

  it('stands above a control that floats at the bottom of the page while it shows', () => {
    const button = document.createElement('button');
    button.getBoundingClientRect = () => ({ top: window.innerHeight - 76 }) as DOMRect;
    const lift = noticeClear(button);
    expect(get(noticeLift)).toBe(76);
    lift.destroy();
    expect(get(noticeLift)).toBe(0);
  });
});
