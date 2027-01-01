import { cleanup, render, screen } from '@testing-library/svelte';
import { afterEach, describe, expect, it } from 'vitest';
import type { SourcePool as Pool } from '../../lib/sources/types';
import SourcePool from './SourcePool.svelte';
import { pool as limited } from './source-test-data';

afterEach(cleanup);

const part = (size: number, open = 0) => ({ size, in_use: 0, idle: open, reconnecting: 0, waiting: 0 });
const box = () => document.querySelector<HTMLElement>('[data-pool]');

describe('the pool of an SFTP source', () => {
  it('draws nothing for a source without a pool', () => {
    render(SourcePool, { pool: undefined });
    expect(box()).toBeNull();
    expect(document.body).toHaveTextContent('');
  });

  it('says how many connections are in use, what the server limits them to, and the last error', () => {
    render(SourcePool, { pool: limited });
    expect(box()).toHaveAttribute('data-pool', 'limited');
    expect(box()).toHaveTextContent('Read 1 of 3 in use, limited to 2 · Write 0 of 2 · Health OK');
    expect(box()).toHaveTextContent(/It connects again at \d{1,2}:\d{2}/);
    expect(screen.getByText(/fewer connections than are set here/)).toHaveClass('text-warn');
    const error = screen.getByText(/the server allows no further connection or session/);
    expect(error).toHaveClass('text-bad');
    expect(error).toHaveTextContent(/^Read: /);
  });

  it('says that nothing is open yet while it is idle', () => {
    render(SourcePool, { pool: { state: 'idle', read: part(3), write: part(2), health: part(1) } });
    expect(box()).toHaveAttribute('data-pool', 'idle');
    expect(box()).toHaveTextContent('Read 0 of 3 in use · Write 0 of 2 · Health not connected yet');
    expect(box()).toHaveTextContent('No connection is open yet.');
    expect(box()!.querySelector('.text-bad')).toBeNull();
    expect(box()).not.toHaveTextContent('connects again');
  });

  it('says only the counts while all is well', () => {
    const ok: Pool = { state: 'ok', read: { ...part(3, 1), in_use: 2, waiting: 4 }, write: part(2, 1), health: part(1, 1) };
    render(SourcePool, { pool: ok });
    expect(box()).toHaveAttribute('data-pool', 'ok');
    expect(box()).toHaveTextContent('Read 2 of 3 in use, 4 waiting · Write 0 of 2 · Health OK');
    expect(box()!.querySelector('.text-bad, .text-warn')).toBeNull();
  });

  it('says when it connects again while it is down, and names one error once', () => {
    const failed = { last_error: 'the server refused the sign in', last_error_at: '2027-01-01T03:00:00Z', retry_at: '2027-01-01T03:10:00Z' };
    const down: Pool = { state: 'down', read: { ...part(3), ...failed }, write: { ...part(2), ...failed }, health: { ...part(1), reconnecting: 1, ...failed, retry_at: '0001-01-01T00:00:00Z' } };
    render(SourcePool, { pool: down });
    expect(box()).toHaveAttribute('data-pool', 'down');
    expect(box()).toHaveTextContent('Health reconnecting');
    expect(screen.getByText(/No connection works\. It connects again at \d{1,2}:\d{2}/)).toHaveClass('text-bad');
    const errors = screen.getAllByText(/the server refused the sign in/);
    expect(errors).toHaveLength(1);
    expect(errors[0]).toHaveClass('text-bad');
    expect(errors[0]).toHaveTextContent(/^Read, Write, Health: /);
  });

  it('uses no colour of its own', () => {
    render(SourcePool, { pool: limited });
    expect(box()!.outerHTML).not.toMatch(/style=|#[0-9a-f]{3,8}\b|rgb\(/i);
  });
});
