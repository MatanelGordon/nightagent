<script lang="ts">
  import { onMount } from 'svelte';
  import { APIError, requestJSON } from '../../lib/api';
  import { notify, resolve } from '../../lib/notices';
  import Button from '../../lib/ui/Button.svelte';
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import CopyText from './CopyText.svelte';
  import HookSettings from './HookSettings.svelte';
  import { endpointURL, placeholder, readableOnTheWay, recipes, scopes, tryToken, type ConnectInfo, type Hook, type Scope } from './connect';

  /** The unsaved values of the section mcp, and which of them were changed. */
  export let values: Record<string, unknown>;
  export let changed: Set<string>;
  export let environment: Record<string, string>;
  /** The setting that Save refused, and why. */
  export let refused: { key: string; text: string } | null = null;
  export let onchange: (key: string, value: unknown) => void;

  let info: ConnectInfo | null = null;
  let error = '';
  let fresh: { scope: Scope; token: string } | null = null;
  let asking: { scope: Scope; end: boolean } | null = null;
  let busy = false;
  let testToken = '';
  let result: { ok: boolean; text: string } | null = null;

  const words = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);
  async function load() {
    try { info = await requestJSON<ConnectInfo>('connect'); error = ''; }
    catch (reason) { error = words(reason); }
  }
  onMount(() => { void load(); });

  // A saved change can bring other tools or hooks.
  let before = 0;
  $: { if (before > 0 && changed.size === 0) void load(); before = changed.size; }

  async function change(scope: Scope, end: boolean) {
    busy = true;
    try {
      const answer = await requestJSON<{ token?: string; tokens: Record<Scope, boolean> }>(end ? 'connect/revoke' : 'connect/token', { method: 'POST', body: end ? { scope } : { scope, replace: info?.tokens[scope] === true } });
      if (info) info = { ...info, tokens: answer.tokens };
      if (answer.token) { fresh = { scope, token: answer.token }; testToken = answer.token; }
      else if (fresh?.scope === scope) { fresh = null; testToken = ''; }
      result = null;
      resolve('action:connect-token');
    } catch (reason) {
      if (reason instanceof APIError && reason.code === 'exists') { // Another tab made one meanwhile.
        await load();
        busy = false; asking = { scope, end };
        return;
      }
      notify({ tone: 'error', text: end ? 'The token was not taken back. Try again.' : 'No token was made. Try again.', detail: words(reason), key: 'action:connect-token' });
    }
    busy = false; asking = null;
  }
  function want(scope: Scope, end: boolean) {
    if (info?.tokens[scope]) asking = { scope, end }; else void change(scope, end);
  }
  async function test() {
    if (!info) return;
    busy = true; result = null;
    try {
      const tools = await tryToken(endpointURL(info.path), testToken);
      result = { ok: true, text: `It works. A session with this token sees ${tools.length} tools: ${tools.join(', ')}.` };
    } catch (reason) { result = { ok: false, text: words(reason) }; }
    finally { busy = false; }
  }

  $: on = values.enabled === true;
  $: url = info ? endpointURL(info.path) : '';
  $: titleOf = (scope: Scope) => scopes.find((item) => item.id === scope)?.title ?? scope;
</script>

{#if error}<div class="mt-5 rounded-panel border border-bad/40 bg-bad/10 p-4" role="alert"><p class="break-words text-bad">{error}</p><div class="mt-3"><Button label="Try again" onclick={load} /></div></div>
{:else if !info}<p class="py-12 text-center text-muted" role="status">Loading…</p>
{:else}
  <div id="setting-mcp-enabled" data-key="mcp.enabled" role="group" aria-labelledby="mcp-enabled-name" tabindex="-1" class="mt-5 flex items-center gap-3 rounded-panel border border-line p-4"><span class="min-w-0 flex-1"><span id="mcp-enabled-name" class="block font-semibold">Let AI sessions connect</span><span class="help block break-all">{on ? 'Sessions with a token can use' : 'When on, sessions with a token can use'} <span class="font-mono">{url}</span></span></span><Switch label="Let AI sessions connect" checked={on} disabled={!!environment['mcp.enabled']} onchange={(next) => onchange('mcp.enabled', next)} /></div>
  {#if !info.login}<p class="mt-3 rounded-panel border border-warn/40 bg-warn/10 p-3 text-warn">This page has no login, so everyone who can open it can make a token. Set a user name and password under Server, then make new tokens.</p>{/if}
  {#if readableOnTheWay(url)}<p class="mt-3 rounded-panel border border-warn/40 bg-warn/10 p-3 text-warn">You opened this page over plain http, so a token could be read on the way. Use https, or a private network such as a VPN.</p>{/if}

  <h3 class="mt-8 font-semibold">Access tokens</h3>
  <p class="mt-1 text-[12px] text-muted">A session shows one of them instead of your password. NightAgent keeps only a fingerprint, so a token is shown once.</p>
  <ul class="mt-3 divide-y divide-line overflow-hidden rounded-panel border border-line" aria-label="Access tokens">{#each scopes as scope}
    {@const locked = info.environment[scope.id]}
    <li id={`setting-mcp-${scope.id}`} data-key={`mcp.${scope.id}_token_sha256`} aria-labelledby={`mcp-${scope.id}-name`} class="flex flex-wrap items-center gap-x-3 gap-y-2 bg-ink-850 p-4"><span class="min-w-[220px] flex-1"><span id={`mcp-${scope.id}-name`} class="font-semibold">{scope.title}</span><span class={`ml-2 text-[12px] ${info.tokens[scope.id] ? 'text-ok' : 'text-faint'}`}>{info.tokens[scope.id] ? 'In use' : 'None'}</span><span class="help block">{scope.text}{#if locked}{' '}Set by <span class="font-mono">{locked}</span>.{/if}</span></span>
      {#if !locked}<button type="button" class="btn" disabled={busy} aria-label={`${info.tokens[scope.id] ? 'Make a new' : 'Make a'} token: ${scope.title}`} on:click={() => want(scope.id, false)}>{info.tokens[scope.id] ? 'Make a new one' : 'Make a token'}</button>{#if info.tokens[scope.id]}<button type="button" class="btn-quiet" disabled={busy} aria-label={`Take back the token: ${scope.title}`} on:click={() => want(scope.id, true)}>Take back</button>{/if}{/if}</li>
  {/each}</ul>
  {#if fresh}<div class="mt-3 rounded-panel border border-accent/40 bg-accent/10 p-4" role="status"><p class="font-semibold">Copy the new token now: {titleOf(fresh.scope)}</p><p class="help">It is not shown again after you leave this tab. The commands below have it filled in.</p><CopyText label="the new token" text={fresh.token} /></div>{/if}

  <h3 class="mt-8 font-semibold">Connect a session</h3>
  {#if !on}<p class="mt-1 text-[12px] text-warn">Connecting is switched off. Switch it on above and save first.</p>{/if}
  {#each recipes(url, fresh?.token ?? placeholder) as recipe, i}<details class="mt-3 rounded-panel border border-line p-4" open={i === 0}><summary class="cursor-pointer font-medium">{recipe.title}</summary><p class="help mt-2">{recipe.note}</p><CopyText label={`the command for ${recipe.title}`} text={recipe.text} /></details>{/each}

  <form class="mt-5" on:submit|preventDefault={test}><label class="label" for="connect-test">Test a token</label><div class="mt-1 flex gap-2"><input id="connect-test" class="input font-mono" type="password" autocomplete="off" spellcheck="false" placeholder="nightagent_…" bind:value={testToken}><button type="submit" class="btn flex-none" disabled={busy || !testToken.trim()}>Test</button></div></form>
  {#if result}<p class={`mt-2 break-words text-[13px] ${result.ok ? 'text-ok' : 'text-bad'}`} role="status">{result.text}</p>{/if}

  <h3 class="mt-8 font-semibold">What a session sees</h3>
  <p class="mt-1 text-[12px] text-muted">These tools, and the last runs with their answers and reports. Never your settings, tokens or passwords.</p>
  <ul class="mt-3 space-y-2" aria-label="Tools">{#each info.tools as tool}<li class="text-[13px]"><details><summary class="cursor-pointer"><span class="font-mono">{tool.name}</span><span class="text-muted">{' · '}{tool.title}</span>{#if tool.writes}<span class="ml-2 text-[11px] text-warn">Read and change only</span>{/if}{#if tool.hidden}<span class="ml-2 text-[11px] text-faint">Not offered now</span>{/if}</summary><p class="help mt-1">{tool.about}</p></details></li>{/each}
    <li class="text-[13px]"><details><summary class="cursor-pointer">Instructions</summary><p class="help mt-1 whitespace-pre-line">{info.instructions}</p></details></li></ul>
  <div id="setting-mcp-assistant" data-key="mcp.assistant" role="group" aria-labelledby="mcp-assistant-name" tabindex="-1" class="mt-4 flex items-center gap-3 rounded-panel border border-line p-4"><span class="min-w-0 flex-1"><span id="mcp-assistant-name" class="block font-semibold">Helper model</span><span class="help block">{#if info.assistant_model}Answers <span class="font-mono">night_ask</span> in plain words with {info.assistant_model}. It sees names and states, never the text of a prompt, answer or report, and can only prepare changes.{:else}{info.assistant_problem}{/if}</span></span><Switch label="Helper model" checked={values.assistant === true} disabled={!!environment['mcp.assistant']} onchange={(next) => onchange('mcp.assistant', next)} /></div>

  <HookSettings hooks={(values.hooks as Hook[] | null) ?? []} {info} unsaved={changed.has('mcp.hooks')} locked={environment['mcp.hooks'] ?? ''} refused={refused?.key === 'mcp.hooks' ? refused.text : ''} onchange={(next) => onchange('mcp.hooks', next)} ontested={load} />
  {#if refused && refused.key !== 'mcp.hooks'}<p class="mt-3 text-[12px] text-bad" role="alert">{refused.text}</p>{/if}
{/if}

{#if asking}{@const scope = asking.scope}{@const end = asking.end}<Dialog title={end ? 'Take back this token?' : 'Make a new token?'} onclose={() => !busy && (asking = null)}><p class="mt-2 text-muted">Every session that uses the present token “{titleOf(scope)}” stops working at once{end ? '' : ', until it gets the new one'}.</p><svelte:fragment slot="actions"><button type="button" class="btn" data-autofocus disabled={busy} on:click={() => asking = null}>Keep it</button><button type="button" class="btn-primary" disabled={busy} on:click={() => change(scope, end)}>{end ? 'Take back' : 'Make a new token'}</button></svelte:fragment></Dialog>{/if}
