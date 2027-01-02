import { readFileSync } from 'node:fs';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { tick } from 'svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { APIError } from '../api';
import NoticeHost from './NoticeHost.svelte';
import Dialog from '../ui/Dialog.svelte';
import { actionErrorDetail, dismiss, notices, notify, resolve } from './index';
import { lastPlace } from './place';

const logUI = vi.hoisted(() => vi.fn());
vi.mock('../uilog', () => ({ logUI, installUILog: () => () => undefined }));

// jsdom has no layout: every box is 300 by 120 pixels in a window of 1024 by 768.
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(300);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(120);
  HTMLElement.prototype.setPointerCapture = vi.fn();
});

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  logUI.mockClear();
  lastPlace.at = null;
  vi.useRealTimers();
  vi.restoreAllMocks();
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

  it('keeps a warning as long as an error', () => {
    notify({ tone: 'warning', text: 'Warning' });
    for (const text of ['1', '2', '3', '4']) notify({ tone: 'info', text });
    expect(get(notices).map(({ text }) => text)).toEqual(['4', '3', '2', 'Warning']);
    expect(logUI).not.toHaveBeenCalled();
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
});

const box = (text: string) => screen.getByText(text).closest<HTMLElement>('[data-notice]')!;
const bar = (text: string) => within(box(text)).getByRole('group');
const place = (text: string) => (/translate\((-?\d+)px, (-?\d+)px\)/.exec(box(text).style.transform) ?? []).slice(1).map(Number);
const pointer = (clientX: number, clientY: number) => ({ pointerId: 1, isPrimary: true, button: 0, clientX, clientY });

describe('the message box', () => {
  it('has roles, names, details, a link, an action, OK and a close button', async () => {
    const user = userEvent.setup();
    const action = vi.fn();
    notify({
      tone: 'error', text: 'Could not start', detail: 'Choose a prompt first.',
      link: { href: '#prompts', label: 'Open prompts' }, action: { label: 'Try again', run: action }
    });
    render(NoticeHost);

    const notice = within(screen.getByRole('region', { name: 'Notices' })).getByRole('alert', { name: 'Error' });
    expect(notice).toHaveAttribute('aria-live', 'assertive');
    expect(notice).toHaveTextContent('Could not start');
    expect(notice).toHaveTextContent('Choose a prompt first.');
    expect(screen.getByRole('group', { name: 'Error. The arrow keys move this message.' })).toHaveAttribute('tabindex', '0');
    expect(screen.getByRole('link', { name: 'Open prompts' })).toHaveAttribute('href', '#prompts');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(action).toHaveBeenCalledOnce();
    await user.click(screen.getByRole('button', { name: 'Dismiss message' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it.each([
    ['success', 'status', 'Done', 'polite'], ['info', 'status', 'Information', 'polite'],
    ['warning', 'alert', 'Warning', 'assertive'], ['error', 'alert', 'Error', 'assertive']
  ] as const)('shows a message of the kind %s as %s with the title %s', async (tone, role, title, live) => {
    notify({ tone, text: 'Words' });
    render(NoticeHost);
    expect(screen.getByRole(role, { name: title })).toHaveAttribute('aria-live', live);
    await userEvent.setup().click(screen.getByRole('button', { name: 'OK' }));
    expect(screen.queryByText('Words')).toBeNull();
  });

  it('is at the end of the body and leaves with its host', () => {
    const { unmount } = render(NoticeHost);
    expect(document.body.lastElementChild).toBe(screen.getByRole('region', { name: 'Notices' }));
    unmount();
    expect(screen.queryByRole('region', { name: 'Notices' })).toBeNull();
  });

  it('keeps every rule of its style sheet to itself and loads nothing', () => {
    const sheet = readFileSync('src/lib/notices/win98.css', 'utf8');
    const rules = sheet.replace(/\/\*[^]*?\*\//g, '').replace(/@media[^{]*\{/g, '');
    const selectors = [...rules.matchAll(/([^{}]+)\{[^{}]*\}/g)].flatMap(([, list]) => list.split(',')).map((selector) => selector.trim());
    expect(selectors.length).toBeGreaterThan(10);
    expect(selectors.filter((selector) => !/^\.nt-win98(?![\w-])/.test(selector))).toEqual([]);
    expect(sheet).not.toMatch(/@import|@font-face|url\(|animation|transition/);
  });

  it('hides success after six active seconds and waits under the pointer', async () => {
    vi.useFakeTimers();
    notify({ tone: 'success', text: 'Saved' });
    render(NoticeHost);
    const status = screen.getByRole('status');

    await vi.advanceTimersByTimeAsync(4_000);
    await fireEvent.pointerEnter(status);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(screen.getByRole('status')).toBeVisible();
    await fireEvent.pointerLeave(status);
    await vi.advanceTimersByTimeAsync(1_999);
    expect(screen.getByRole('status')).toBeVisible();
    await vi.advanceTimersByTimeAsync(1);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('waits under the pointer also when its error has become a success there', async () => {
    vi.useFakeTimers();
    notify({ tone: 'error', text: 'Not saved', key: 'save' });
    render(NoticeHost);
    await fireEvent.pointerEnter(screen.getByRole('alert'));
    notify({ tone: 'success', text: 'Saved', key: 'save' });
    await vi.advanceTimersByTimeAsync(10_000);
    await fireEvent.pointerLeave(screen.getByRole('status'));
    await vi.advanceTimersByTimeAsync(5_999);
    expect(screen.getByRole('status')).toBeVisible();
    await vi.advanceTimersByTimeAsync(1);
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('waits while the focus is inside it', async () => {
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

  it('keeps errors and warnings', async () => {
    vi.useFakeTimers();
    notify({ tone: 'error', text: 'Broken' });
    notify({ tone: 'warning', text: 'Careful' });
    render(NoticeHost);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(screen.getAllByRole('alert')).toHaveLength(2);
  });

  it('moves with the pointer, stops at the edges and stays open while it is dragged', async () => {
    vi.useFakeTimers();
    notify({ tone: 'info', text: 'Move me' });
    render(NoticeHost);
    expect(place('Move me')).toEqual([16, 768 - 160 - 120]);

    await fireEvent.pointerDown(bar('Move me'), pointer(20, 500));
    await fireEvent.pointerMove(bar('Move me'), pointer(120, 300));
    expect(place('Move me')).toEqual([116, 288]);
    await fireEvent.pointerMove(bar('Move me'), { ...pointer(600, 600), pointerId: 2 });
    expect(place('Move me')).toEqual([116, 288]);
    await fireEvent.pointerMove(bar('Move me'), pointer(9_000, 9_000));
    expect(place('Move me')).toEqual([1024 - 8 - 300, 768 - 8 - 120]);
    await fireEvent.pointerMove(bar('Move me'), pointer(-9_000, -9_000));
    expect(place('Move me')).toEqual([8, 8]);

    await vi.advanceTimersByTimeAsync(20_000);
    expect(screen.getByRole('status')).toBeVisible();
    await fireEvent.lostPointerCapture(bar('Move me'), pointer(0, 0));
    await fireEvent.pointerMove(bar('Move me'), pointer(500, 500));
    expect(place('Move me')).toEqual([8, 8]);
    await vi.advanceTimersByTimeAsync(6_000);
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('does not begin a drag on the close button or with another mouse button', async () => {
    notify({ tone: 'error', text: 'Still' });
    render(NoticeHost);
    const at = place('Still');
    await fireEvent.pointerDown(screen.getByRole('button', { name: 'Dismiss message' }), pointer(20, 500));
    await fireEvent.pointerMove(bar('Still'), pointer(200, 200));
    await fireEvent.pointerDown(bar('Still'), { ...pointer(20, 500), button: 2 });
    await fireEvent.pointerMove(bar('Still'), pointer(200, 200));
    expect(place('Still')).toEqual(at);
  });

  it('opens the next message where the last one was moved to', async () => {
    notify({ tone: 'error', text: 'First' });
    render(NoticeHost);
    bar('First').focus();
    await userEvent.setup().keyboard('{ArrowRight}{ArrowUp}{Shift>}{ArrowRight}{ArrowDown}{/Shift}');
    const at = [16 + 8 + 32, 488 - 8 + 32];
    expect(place('First')).toEqual(at);
    dismiss(get(notices)[0].id);
    notify({ tone: 'info', text: 'Second' });
    await screen.findByText('Second');
    expect(place('Second')).toEqual(at);
  });

  it('comes back into sight when the window or a keyboard leaves less room', async () => {
    notify({ tone: 'error', text: 'Here' });
    render(NoticeHost);
    await fireEvent.pointerDown(bar('Here'), pointer(16, 488));
    await fireEvent.pointerMove(bar('Here'), pointer(700, 600));
    await fireEvent.lostPointerCapture(bar('Here'), pointer(700, 600));
    vi.stubGlobal('visualViewport', { offsetLeft: 0, offsetTop: 0, width: 390, height: 300 });
    await fireEvent(window, new Event('resize'));
    expect(place('Here')).toEqual([82, 172]);
    expect(box('Here').style.getPropertyValue('--room-y')).toBe('300px');
    vi.unstubAllGlobals();
    await fireEvent(window, new Event('resize'));
    expect(place('Here')).toEqual([700, 600]);
  });

  it('puts messages in steps, the newest on top, and brings the one that is pressed to the front', async () => {
    render(NoticeHost);
    for (const text of ['One', 'Two', 'Three']) notify({ tone: 'error', text });
    await screen.findByText('Three');
    expect(['One', 'Two', 'Three'].map(place)).toEqual([[16, 488], [40, 520], [64, 552]]);
    const layer = (text: string) => Number(box(text).style.zIndex);
    expect(layer('Three')).toBeGreaterThan(layer('Two'));
    expect(layer('Two')).toBeGreaterThan(layer('One'));
    await fireEvent.pointerDown(box('One'));
    expect(layer('One')).toBeGreaterThan(layer('Three'));
    expect(place('Two')).toEqual([40, 520]);
  });

  it('gives a box that opens above a higher floor a step of its own, also after a resize', async () => {
    notify({ tone: 'error', text: 'Older' });
    render(NoticeHost);
    await screen.findByText('Older');
    const bar = document.createElement('div');
    bar.setAttribute('data-notice-floor', '');
    bar.style.position = 'fixed';
    bar.getBoundingClientRect = () => ({ top: 634, bottom: 704, width: 1024, height: 70 }) as DOMRect;
    document.body.append(bar);
    notify({ tone: 'error', text: 'Newer' });
    await screen.findByText('Newer');
    expect(place('Newer')).not.toEqual(place('Older'));
    await fireEvent(window, new Event('resize'));
    expect(place('Newer')).not.toEqual(place('Older'));
    bar.remove();
  });

  it('counts a box that was dragged past the edge as the one that holds its place, also when the view grows', async () => {
    const height = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get');
    const seen = (room: number) => vi.stubGlobal('visualViewport', { offsetLeft: 0, offsetTop: 0, width: 390, height: room, addEventListener: vi.fn(), removeEventListener: vi.fn() });
    seen(500);
    notify({ tone: 'error', text: 'Dragged' });
    render(NoticeHost);
    const [x, y] = place('Dragged');
    await fireEvent.pointerDown(bar('Dragged'), pointer(x, y));
    await fireEvent.pointerMove(bar('Dragged'), pointer(16.4, 900.6));
    await fireEvent.lostPointerCapture(bar('Dragged'), pointer(16.4, 900.6));
    expect(place('Dragged')).toEqual([16, 372]);
    height.mockImplementation(function (this: HTMLElement) { return this.textContent?.includes('Higher') ? 190 : 120; });
    notify({ tone: 'error', text: 'Higher' });
    await screen.findByText('Higher');
    seen(844);
    await fireEvent(window, new Event('resize'));
    expect(place('Dragged')).toEqual([16, 372]);
    expect(place('Higher')).not.toEqual([16, 372]);
    for (const notice of get(notices)) dismiss(notice.id);
    await tick();
    vi.unstubAllGlobals();
  });

  it('takes no focus, and gives it back to the field the person typed in', async () => {
    const user = userEvent.setup();
    const field = document.createElement('input');
    document.body.append(field);
    render(NoticeHost);
    await user.click(field);
    notify({ tone: 'error', text: 'Not saved' });
    await screen.findByRole('alert');
    expect(field).toHaveFocus();
    await user.pointer({ keys: '[MouseLeft]', target: bar('Not saved') });
    expect(field).toHaveFocus();
    await user.click(screen.getByRole('button', { name: 'OK' }));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(field).toHaveFocus();

    // Also when the page takes its message back.
    notify({ tone: 'error', text: 'No connection', key: 'load' });
    await screen.findByRole('alert');
    bar('No connection').focus();
    resolve('load');
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(field).toHaveFocus();
    field.remove();
  });

  it('counts the focus as inside while the person looks at another window', async () => {
    vi.useFakeTimers();
    const field = document.createElement('input');
    document.body.append(field);
    notify({ tone: 'info', text: 'Read me' });
    render(NoticeHost);
    field.focus();
    bar('Read me').focus();
    // The browser says that the focus left, while the element stays the active one.
    await fireEvent.focusOut(bar('Read me'));
    await vi.advanceTimersByTimeAsync(20_000);
    expect(screen.getByRole('status')).toBeVisible();
    await fireEvent.focusIn(bar('Read me'));
    field.focus();
    await vi.advanceTimersByTimeAsync(6_000);
    expect(screen.queryByRole('status')).toBeNull();
    field.remove();
  });

  it('leaves Escape to the page while only a message that goes by itself is open', async () => {
    const user = userEvent.setup();
    const page = vi.fn();
    window.addEventListener('keydown', page);
    render(NoticeHost);
    notify({ tone: 'success', text: 'Saved' });
    await screen.findByRole('status');
    await user.keyboard('{Escape}');
    expect(page).toHaveBeenCalledOnce();
    expect(screen.getByRole('status')).toBeVisible();
    bar('Saved').focus();
    await user.keyboard('{Escape}');
    expect(page).toHaveBeenCalledOnce();
    expect(screen.queryByRole('status')).toBeNull();
    window.removeEventListener('keydown', page);
  });

  it('closes with Escape the message that has the focus, otherwise the newest error, and never from a field', async () => {
    const user = userEvent.setup();
    const field = document.createElement('input');
    document.body.append(field);
    render(NoticeHost);
    for (const text of ['One', 'Two', 'Three']) notify({ tone: 'error', text });
    await screen.findByText('Three');
    const left = () => screen.queryAllByRole('alert').map((item) => item.querySelector('p')?.textContent);

    field.focus();
    await user.keyboard('{Escape}');
    expect(left()).toEqual(['One', 'Two', 'Three']);
    bar('Two').focus();
    await user.keyboard('{Escape}');
    expect(left()).toEqual(['One', 'Three']);
    field.blur();
    await user.keyboard('{Escape}');
    expect(left()).toEqual(['One']);
    bar('One').focus();
    await user.keyboard('{Enter}');
    expect(left()).toEqual([]);
    field.remove();
  });

  it('lies over a question: Tab goes through both, and Escape closes the one that has the focus', async () => {
    const user = userEvent.setup();
    const onclose = vi.fn();
    render(NoticeHost);
    render(Dialog, { title: 'Sure?', confirm: 'Yes', onconfirm: () => undefined, onclose });
    notify({ tone: 'error', text: 'Not saved' });
    await screen.findByRole('alert');

    const cancel = screen.getByRole('button', { name: 'Cancel' });
    const stops = [screen.getByRole('button', { name: 'Yes' }), bar('Not saved'), screen.getByRole('button', { name: 'Dismiss message' }), screen.getByRole('button', { name: 'OK' }), cancel];
    expect(cancel).toHaveFocus();
    for (const stop of stops) {
      await user.tab();
      expect(stop).toHaveFocus();
    }
    await user.tab({ shift: true });
    expect(screen.getByRole('button', { name: 'OK' })).toHaveFocus();

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(onclose).not.toHaveBeenCalled();
    expect(cancel).toHaveFocus();
    notify({ tone: 'error', text: 'Again' });
    await screen.findByRole('alert');
    await user.keyboard('{Escape}');
    expect(onclose).toHaveBeenCalledOnce();
    expect(screen.getByRole('alert')).toBeVisible();
  });
});
