<script lang="ts">
  import { requestJSON } from '../../lib/api';
  import { builtInTheme, type Theme } from '../../lib/theme';

  export let value = '';
  export let saved = '';
  export let lockedBy = '';
  export let onchange: (name: string) => void = () => {};

  let folder = '';
  let themes: Theme[] = [];
  let problem = '';
  let listed = false;
  // Read whenever Appearance opens, so a file that was added or changed meanwhile is there.
  requestJSON<{ folder: string; themes: Theme[] }>('themes')
    .then((answer) => { folder = answer.folder; themes = answer.themes; listed = true; })
    .catch((reason) => { problem = reason instanceof Error ? reason.message : String(reason); });
  $: choices = [builtInTheme, ...themes];
  // A colour or corner that a file does not set is the built-in one, as on the page.
  const sample = (theme: Theme, key: keyof Theme['colors']) => theme.colors[key] || builtInTheme.colors[key];
</script>

<div id="setting-ui-theme" data-key="ui.theme" role="radiogroup" aria-label="Theme" tabindex="-1" class="mt-6 flex flex-wrap gap-x-3 gap-y-4">
  {#each choices as theme (theme.name)}
    <label class="group w-[108px] cursor-pointer has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60" data-theme={theme.name}>
      <input type="radio" name="ui-theme" class="peer sr-only" value={theme.name} checked={value === theme.name} disabled={!!lockedBy} on:change={() => onchange(theme.name)}>
      <span aria-hidden="true" class="theme-sample block h-[72px] border border-line-strong p-2.5 peer-checked:outline-2 peer-checked:outline-offset-2 peer-checked:outline-accent peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-fg"
        style:--sample-ground={sample(theme, 'ground')} style:--sample-panel={sample(theme, 'panel')} style:--sample-text={sample(theme, 'text')} style:--sample-accent={sample(theme, 'accent')} style:--sample-radius={theme.radius || builtInTheme.radius}>
        <span class="theme-panel flex h-full flex-col gap-1.5 p-2"><i class="w-3/4"></i><i class="w-1/2 opacity-50"></i><b class="ml-auto mt-auto"></b></span>
      </span>
      <span class="mt-2 flex items-center gap-1.5 text-[13px] text-muted group-has-[:checked]:font-semibold group-has-[:checked]:text-fg"><span class="min-w-0 truncate">{theme.title}</span></span>
    </label>
  {/each}
</div>
{#if lockedBy}<p class="help mt-3">Set by <span class="font-mono">{lockedBy}</span></p>{/if}
{#if problem}<p class="mt-4 text-[13px] text-warn" role="status">The themes could not be listed. {problem}</p>
{:else if listed}
  {#if saved && !themes.some((theme) => theme.name === saved)}<p class="mt-4 text-[13px] text-warn" role="status">The file <span class="font-mono">{saved}.css</span> is missing from the folder below or cannot be read, so the page has the look of NightAgent. Put the file back or choose another theme.</p>{/if}
  <p class="help mt-4">Each theme is a CSS file in <span class="break-all font-mono">{folder}</span>. Change one or copy it to add your own.</p>
{/if}

<style>
  /* A sample keeps the corners of its own theme, whatever the theme of the page says about corners. */
  .theme-sample, .theme-panel, .theme-panel > * { border-radius: var(--sample-radius) !important; }
  .theme-sample { background: var(--sample-ground); }
  .theme-panel { background: var(--sample-panel); }
  .theme-panel i { display: block; height: 3px; background: var(--sample-text); }
  .theme-panel b { display: block; width: 26px; height: 9px; background: var(--sample-accent); }
</style>
