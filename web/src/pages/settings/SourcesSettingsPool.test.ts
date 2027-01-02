import { render, screen, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import SourcesSettings from './SourcesSettings.svelte';
import { depot, service, share, writer } from './source-test-data';

// The health cell of the list says how the connections of an SFTP source are doing, so nobody has to open the sheet for it.

beforeEach(() => {
  vi.stubGlobal('fetch', service([share, depot]).fetcher);
});
afterEach(() => {
  vi.unstubAllGlobals();
  window.location.hash = '';
});

describe('the pool of an SFTP source in the list of sources', () => {
  it('shows the connections and the last error on the row of the SFTP source only', async () => {
    render(SourcesSettings);
    await screen.findByText('Depot');
    const pools = document.querySelectorAll<HTMLElement>('[data-pool]');
    expect(pools).toHaveLength(1);
    const pool = pools[0];
    expect(pool).toHaveAttribute('data-pool', 'limited');
    expect(pool).toHaveTextContent('Read 1 of 3 in use, 1 idle, limited to 2 · Write not used (read only) · Health OK, 1 idle');
    expect(within(pool).getByText(/the server allows no further connection or session/)).toHaveClass('text-bad');
    expect(pool.closest('li, tr, [role="row"], article, section')).toHaveTextContent('Depot');
  });

  it('shows the write connections of a source that may write, and says so when it may not', async () => {
    vi.stubGlobal('fetch', service([share, depot, writer]).fetcher);
    render(SourcesSettings);
    await screen.findByText('Writer');
    const pools = document.querySelectorAll<HTMLElement>('[data-pool]');
    expect(pools).toHaveLength(2);
    expect(pools[0]).toHaveTextContent('Write not used (read only)');
    expect(pools[0]).not.toHaveTextContent('Write 0 of 2');
    expect(pools[1]).toHaveTextContent('Read 0 of 3 in use, 1 idle · Write 1 of 1 in use, 0 idle, 2 waiting · Health OK, 1 idle');
    expect(within(pools[1]).getByText(/Write: the connection was lost/)).toBeVisible();
  });

  it('draws no last error of the write connections for a read-only source', async () => {
    const quiet = { ...writer, read_only: true, status: { ...writer.status, pool: { ...writer.status.pool!, state: 'limited' as const } } };
    vi.stubGlobal('fetch', service([share, quiet]).fetcher);
    render(SourcesSettings);
    await screen.findByText('Writer');
    const pool = document.querySelector<HTMLElement>('[data-pool]')!;
    expect(pool).toHaveTextContent('Write not used (read only)');
    expect(pool).not.toHaveTextContent('the connection was lost');
  });

  it('names the folder of the SFTP source and its place, not a bucket', async () => {
    render(SourcesSettings);
    await screen.findByText('Depot');
    const row = screen.getByRole('button', { name: 'Open Depot' });
    expect(row).toHaveTextContent('Folder sftp://sftp.example.com/prompts');
    expect(row).not.toHaveTextContent('Bucket');
  });
});
