import { onDestroy } from 'svelte';
import { writable, type Readable } from 'svelte/store';
import { APIError } from '../api';
import { logUI } from '../uilog';

export type Tone = 'error' | 'success' | 'info';
export type Notice = {
  id: string;
  tone: Tone;
  text: string;
  detail?: string;
  key?: string;
  link?: { href: string; label: string };
  action?: { label: string; run: () => void };
};
export type NoticeInput = Omit<Notice, 'id'>;

type TimerState = {
  timer?: ReturnType<typeof setTimeout>;
  remaining: number;
  started: number;
  pauses: number;
};

const store = writable<Notice[]>([]);
const timers = new Map<string, TimerState>();
let current: Notice[] = [];
let nextID = 1;
store.subscribe((value) => { current = value; });

export const notices: Readable<Notice[]> = { subscribe: store.subscribe };

// Only one page action bar is mounted at a time. Leave room for it even when its buttons wrap.
export const noticeLift = writable(0);

export function actionBar(node: HTMLElement) {
  const observer = new ResizeObserver(() => noticeLift.set(node.offsetHeight + 16));
  observer.observe(node);
  return { destroy() { observer.disconnect(); noticeLift.set(0); } };
}

// A control that floats at the bottom of a page: notices stand above its top edge while it shows.
export function noticeClear(node: HTMLElement) {
  const measure = () => noticeLift.set(Math.max(0, window.innerHeight - node.getBoundingClientRect().top));
  measure();
  window.addEventListener('resize', measure);
  return { destroy() { window.removeEventListener('resize', measure); noticeLift.set(0); } };
}

export function actionErrorDetail(caught: unknown): string | undefined {
  if (!(caught instanceof Error)) return undefined;
  const status = caught instanceof APIError
    ? caught.status
    : 'status' in caught && typeof caught.status === 'number' ? caught.status : 0;
  if (status < 400 || status > 499) return undefined;
  return caught.message.trim() || undefined;
}

function clearTimer(id: string): void {
  const state = timers.get(id);
  if (state?.timer) clearTimeout(state.timer);
  timers.delete(id);
}

function startTimer(id: string, remaining = 6_000): void {
  const pauses = timers.get(id)?.pauses ?? 0;
  clearTimer(id);
  const state: TimerState = { remaining, started: Date.now(), pauses };
  if (pauses === 0) state.timer = setTimeout(() => dismiss(id), remaining);
  timers.set(id, state);
}

export function notify(input: NoticeInput): string {
  const existing = input.key ? current.find((notice) => notice.key === input.key) : undefined;
  const id = existing?.id ?? `notice-${nextID++}`;
  const notice: Notice = { id, ...input };
  let removed: Notice | undefined;

  store.update((items) => {
    const next = existing
      ? items.map((item) => item.id === existing.id ? notice : item)
      : [notice, ...items];
    if (next.length <= 4) return next;
    const oldestNonError = next.findLastIndex((item) => item.tone !== 'error');
    const index = oldestNonError >= 0 ? oldestNonError : next.length - 1;
    removed = next[index];
    return next.filter((_, itemIndex) => itemIndex !== index);
  });

  if (removed) clearTimer(removed.id);
  if (input.tone === 'error') {
    clearTimer(id);
    if (!existing || existing.text !== input.text || existing.tone !== 'error') {
      logUI({ event: 'ui.notice', message: input.text });
    }
  } else if (current.some((item) => item.id === id)) {
    startTimer(id);
  }
  return id;
}

export function dismiss(id: string): void {
  clearTimer(id);
  store.update((items) => items.filter((notice) => notice.id !== id));
}

export function resolve(key: string): void {
  const match = current.find((notice) => notice.key === key);
  if (match) dismiss(match.id);
}

export function resolveLoadsOnDestroy(...names: Array<string | (() => string)>): () => boolean {
  let active = true;
  onDestroy(() => {
    active = false;
    for (const name of names) resolve(`load:${typeof name === 'function' ? name() : name}`);
  });
  return () => active;
}

export function pause(id: string): void {
  const state = timers.get(id);
  if (!state) return;
  state.pauses += 1;
  if (state.pauses > 1) return;
  if (state.timer) clearTimeout(state.timer);
  state.timer = undefined;
  state.remaining = Math.max(0, state.remaining - (Date.now() - state.started));
}

export function resume(id: string): void {
  const state = timers.get(id);
  if (!state || state.pauses === 0) return;
  state.pauses -= 1;
  if (state.pauses > 0) return;
  state.started = Date.now();
  state.timer = setTimeout(() => dismiss(id), state.remaining);
}
