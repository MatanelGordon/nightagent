<script lang="ts">
  import { APIError, requestJSON } from '../../lib/api';

  // What POST /api/sources/host-key answers. The service only reads the key: it does not sign in and saves nothing.
  type Fetched = { host: string; port: number; type: string; fingerprint: string; host_key: string };

  export let host = '';
  export let port: unknown = 22;
  // current is the host key that is in the form now.
  export let current = '';
  export let onuse: (hostKey: string) => void;

  const failures: Record<number, string> = {
    400: 'The host or the port is not valid.',
    429: 'Another host key is being fetched. Try again in a moment.',
    502: 'The server could not be reached, or it does not speak SSH.',
    504: 'The server did not answer in time.'
  };
  const place = (name: unknown, number: unknown) => `${String(name ?? '').trim()}\n${String(number ?? '').trim()}`;

  let fetching = false;
  let fetched: Fetched | null = null;
  let error = '';
  let note = '';
  // asked is the host and port of the last fetch.
  let asked = '';

  // A key that was fetched from another host or port says nothing about this one.
  $: if (asked && place(host, port) !== asked) forget();
  function forget() { fetched = null; error = ''; note = ''; asked = ''; }

  async function failureText(reason: unknown): Promise<string> {
    if (!(reason instanceof APIError)) return `The host key could not be fetched: ${reason instanceof Error ? reason.message : String(reason)}`.replace(/\.?\s*$/, '.');
    const body = await reason.response.clone().json().catch(() => ({})) as { error?: string };
    return (body.error || failures[reason.status] || reason.message).replace(/\.?\s*$/, '.');
  }

  async function fetchKey() {
    if (fetching) return;
    forget();
    const name = String(host ?? '').trim();
    const number = String(port ?? '').trim() === '' ? 22 : Number(port);
    if (!name) { error = 'Enter the host first.'; return; }
    if (!Number.isInteger(number) || number < 1 || number > 65535) { error = 'Use a port from 1 to 65535.'; return; }
    const sent = place(host, port);
    asked = sent; fetching = true;
    try {
      const answer = await requestJSON<Fetched>('sources/host-key', { method: 'POST', body: { host: name, port: number } });
      if (place(host, port) !== sent) return;
      if (answer?.host_key && answer.type && String(answer.fingerprint ?? '').startsWith('SHA256:')) fetched = answer;
      else error = 'The service gave no host key.';
    } catch (reason) {
      const text = await failureText(reason);
      if (place(host, port) === sent) error = text;
    } finally { fetching = false; }
  }

  // Only this writes the key into the form. It is not saved before the connection was tested and the source saved.
  function use() {
    if (!fetched) return;
    onuse(fetched.host_key);
    fetched = null;
    note = 'The host key is in the form now. Test the connection, then save.';
  }
</script>

<div class="min-w-0 tab:col-span-2" data-host-key>
  <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
    <button type="button" class="btn" aria-disabled={fetching} on:click={fetchKey}>{fetching ? 'Fetching…' : 'Fetch host key'}</button>
    <p class="help min-w-0 flex-1">Asks the server for its key. NightAgent does not sign in for this and saves nothing.</p>
  </div>
  <div class="min-w-0" aria-live="polite">
    {#if error}<p class="help mt-2 break-words text-bad">{error}</p>{/if}
    {#if fetched}
      <div class="mt-2 min-w-0 rounded-panel border border-line bg-ink-800 p-3">
        <dl class="min-w-0 space-y-1">
          <div class="min-w-0"><dt class="text-xs text-muted">Key type</dt><dd class="break-all font-mono text-fg">{fetched.type}</dd></div>
          <div class="min-w-0"><dt class="text-xs text-muted">Fingerprint</dt><dd class="break-all font-mono text-fg">{fetched.fingerprint}</dd></div>
        </dl>
        <p class="help mt-2">Compare this fingerprint with the one the server’s administrator gives you. Use the key only when both are the same.</p>
        {#if fetched.host_key === current.trim()}<p class="mt-2 text-xs text-muted">This is the host key that is in the form.</p>
        {:else}<button type="button" class="btn mt-2" on:click={use}>Use this host key</button>{/if}
      </div>
    {/if}
    {#if note}<p class="help mt-2">{note}</p>{/if}
  </div>
</div>
