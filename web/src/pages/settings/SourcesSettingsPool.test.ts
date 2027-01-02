import { render, screen, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import SourcesSettings from './SourcesSettings.svelte';
import { depot, service, share } from './source-test-data';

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
    expect(pool).toHaveTextContent('Read 1 of 3 in use, 1 idle, limited to 2 · Write 0 of 2 in use, none open · Health OK, 1 idle');
    expect(within(pool).getByText(/the server allows no further connection or session/)).toHaveClass('text-bad');
    expect(pool.closest('li, tr, [role="row"], article, section')).toHaveTextContent('Depot');
  });

  it('names the folder of the SFTP source and its place, not a bucket', async () => {
    render(SourcesSettings);
    await screen.findByText('Depot');
    const row = screen.getByRole('button', { name: 'Open Depot' });
    expect(row).toHaveTextContent('Folder sftp://sftp.example.com/prompts');
    expect(row).not.toHaveTextContent('Bucket');
  });
});
