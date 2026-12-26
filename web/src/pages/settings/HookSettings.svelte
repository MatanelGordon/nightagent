<script lang="ts">
  import { displayZone, instant } from '../../lib/format';
  import { requestJSON } from '../../lib/api';
  import { instant } from '../../lib/format';
  import Switch from '../../lib/ui/Switch.svelte';
  import { argumentLines, eventLabel, hookProblem, type ConnectInfo, type Hook, type HookOutcome } from './connect';

  export let hooks: Hook[];
  export let info: ConnectInfo;
  export let unsaved = false;
  /** The environment variable that holds the hooks, or ''. */
  export let locked = '';
  export let refused = '';
  export let onchange: (hooks: Hook[]) => void;
  export let ontested: () => void | Promise<void> = () => undefined;

  const fresh = () => ({ id: '', events: ['run_finished'] as string[], kind: 'url', url: '', command: '' });
  let draft: ReturnType<typeof fresh> | null = null;
  let problem = '';
  let testing = '';
  let tested: Record<string, string> = {};

  const lastOf = (id: string) => info.hooks.find((hook) => hook.id === id)?.last ?? null;
  const told = (last: HookOutcome, timeZone?: string) => `${last.ok ? 'Last told' : 'Last failed'} ${instant(last.at, { timeZone })}: ${last.text}.`;
  function pick(name: string) {
    if (draft) draft = { ...draft, events: draft.events.includes(name) ? draft.events.filter((item) => item !== name) : [...draft.events, name] };
  }
  function add() {
    if (!draft) return;
    const hook: Hook = { id: draft.id.trim(), events: info.events.filter((name) => draft?.events.includes(name)) };
    if (draft.kind === 'url') hook.url = draft.url.trim(); else hook.command = argumentLines(draft.command);
    problem = hookProblem(hook, hooks);
    if (problem) return;
    onchange([...hooks, hook]);
    draft = null;
  }
  function turn(id: string, on: boolean) {
    onchange(hooks.map((hook) => {
      if (hook.id !== id) return hook;
      const { off: _off, ...rest } = hook;
      return on ? rest : { ...rest, off: true };
    }));
  }
  async function test(id: string) {
    testing = id;
    try {
      const { outcome, output } = await requestJSON<{ outcome: HookOutcome; output: string }>('connect/hook', { method: 'POST', body: { id } });
      tested = { ...tested, [id]: `${outcome.text}.${output ? ` It printed: ${output}` : ''}` };
      await ontested();
    } catch (reason) { tested = { ...tested, [id]: reason instanceof Error ? reason.message : String(reason) }; }
    finally { testing = ''; }
  }
</script>

<section id="setting-mcp-hooks" data-key="mcp.hooks" aria-labelledby="mcp-hooks-name" tabindex="-1" class="mt-8">
<h3 id="mcp-hooks-name" class="font-semibold">Hooks</h3>
<p class="mt-1 text-xs text-muted">NightAgent itself calls an address or runs a command when something happened, also when no session is connected. There is no second try; Logs shows each delivery.</p>
<p id="setting-mcp-hook-commands" data-key="mcp.hook_commands" role="group" aria-labelledby="mcp-hook-commands-name" class="help mt-1"><span id="mcp-hook-commands-name">Hooks that run a command</span>{info.hook_commands ? ' are allowed.' : ' are not allowed.'} Only the configuration file or the environment can change this, with <span class="font-mono">mcp.hook_commands</span>.</p>
{#if locked}<p class="help mt-1">Set by <span class="font-mono">{locked}</span></p>{/if}
{#if refused}<p class="mt-2 break-words text-xs text-bad" role="alert">{refused}</p>{/if}
{#if hooks.length}<ul class="mt-3 divide-y divide-line overflow-hidden rounded-panel border border-line" aria-label="Hooks">{#each hooks as hook (hook.id)}
  {@const last = lastOf(hook.id)}
  <li class="bg-ink-850 p-4"><div class="flex items-center gap-3"><span class="min-w-0 flex-1"><span class="font-semibold">{hook.id}</span><span class="help block">{hook.events.map(eventLabel).join(', ')}{hook.run ? ` · run ${hook.run}` : ''}{hook.step ? ` · step ${hook.step}` : ''}</span></span><Switch label={`Hook ${hook.id}`} checked={!hook.off} disabled={!!locked} onchange={(on) => turn(hook.id, on)} /></div>
    <p class="mt-1 break-all font-mono text-xs text-muted">{hook.url ?? (hook.command ?? []).join(' ')}</p>
    {#if hook.command?.length && !info.hook_commands}<p class="mt-1 text-xs text-warn">It does not run, because commands are not allowed.</p>{/if}
    {#if last}<p class={`mt-1 text-xs ${last.ok ? 'text-faint' : 'text-bad'}`}>{told(last, $displayZone)}</p>{/if}
    <div class="mt-2 flex flex-wrap items-center gap-2"><button type="button" class="btn" disabled={unsaved || !!testing} aria-label={`Test hook ${hook.id}`} on:click={() => test(hook.id)}>{testing === hook.id ? 'Testing…' : 'Test'}</button><button type="button" class="btn-quiet" disabled={!!locked} aria-label={`Remove hook ${hook.id}`} on:click={() => onchange(hooks.filter((other) => other.id !== hook.id))}>Remove</button>{#if unsaved}<span class="help">Save before testing.</span>{:else if tested[hook.id]}<span class="min-w-0 break-words text-xs text-muted" role="status">{tested[hook.id]}</span>{/if}</div></li>
{/each}</ul>{/if}
{#if !locked && !draft && hooks.length < 8}<div class="mt-3"><button type="button" class="btn" on:click={() => { draft = fresh(); problem = ''; }}>Add hook</button></div>{/if}
{#if draft}<form class="mt-3 rounded-panel border border-line p-4" aria-label="New hook" on:submit|preventDefault={add}>
  <label class="label" for="hook-id">Name</label><input id="hook-id" class="input mt-1 font-mono" placeholder="tell-me" autocomplete="off" bind:value={draft.id}>
  <fieldset class="mt-4"><legend class="label">When</legend><div class="mt-1 flex flex-wrap gap-2">{#each info.events as name}<button type="button" class="chip" aria-pressed={draft.events.includes(name)} on:click={() => pick(name)}>{eventLabel(name)}</button>{/each}</div></fieldset>
  {#if info.hook_commands}<fieldset class="mt-4"><legend class="label">Do</legend><div class="mt-1 flex gap-4"><label class="choice"><input type="radio" name="hook-kind" value="url" bind:group={draft.kind}>Call an address</label><label class="choice"><input type="radio" name="hook-kind" value="command" bind:group={draft.kind}>Run a command</label></div></fieldset>{/if}
  {#if draft.kind === 'url'}<div class="mt-4"><label class="label" for="hook-url">Address</label><input id="hook-url" class="input mt-1 font-mono" type="url" placeholder="https://example.com/hook" autocomplete="off" bind:value={draft.url}><p class="help mt-1">It gets a POST with the event, run, step, status and a sentence as JSON.</p></div>
  {:else}<div class="mt-4"><label class="label" for="hook-command">Command, one argument on each line</label><textarea id="hook-command" class="input mt-1 h-auto py-2 font-mono" rows="4" placeholder={'/usr/local/bin/notify\nsend\n{message}'} bind:value={draft.command}></textarea><p class="help mt-1">No shell reads it. {'{event} {run} {step} {status} {message}'} are filled in.</p></div>{/if}
  {#if problem}<p class="mt-3 text-xs text-bad" role="alert">{problem}</p>{/if}
  <div class="mt-4 flex gap-2"><button type="submit" class="btn-primary">Add</button><button type="button" class="btn-quiet" on:click={() => draft = null}>Cancel</button></div>
</form>{/if}
</section>
