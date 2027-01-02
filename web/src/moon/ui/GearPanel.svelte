<script lang="ts">
  // The gear's panel: what most people change (Simple) and the rest (Advanced). Every control saves at once.
  import InterfaceSwitch from '../../lib/interface/InterfaceSwitch.svelte';
  import Segmented from '../../lib/ui/Segmented.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import { modal } from '../../lib/ui/modal';
  import type { ColourLevel, LookID, MoonOptions, PaceID } from '../contracts';
  import { lookNames, moonOptions, saveOptions } from '../options';
  import { levelOf } from '../scene/palette';

  export let open: boolean;
  export let onclose: () => void;

  const three = (pairs: [string, string][]) => pairs.map(([value, label]) => ({ value, label }));
  const looks = three(([1, 2, 3] as LookID[]).map((id) => [String(id), lookNames[id]]));
  const motion = three([['system', 'System'], ['on', 'On'], ['off', 'Off']]);
  const depths = three([['simple', 'Simple'], ['advanced', 'Advanced']]);
  const colours = three([['off', 'Off'], ['soft', 'Soft'], ['full', 'Full']]);
  const carvings = three([['soft', 'Soft'], ['normal', 'Normal'], ['deep', 'Deep']]);
  const lights = three([['side', 'Side'], ['normal', 'Normal'], ['front', 'Front']]);
  const speeds = three([['calm', 'Calm'], ['normal', 'Normal'], ['fast', 'Fast']]);

  $: options = $moonOptions;
  $: still = options.still === null ? 'system' : options.still ? 'on' : 'off';
  $: colour = levelOf(options.colour[options.look], options.look);
</script>

{#if open}
  <div class="gear-scrim" role="presentation" on:pointerdown|self={onclose}>
    <div use:modal={{ onescape: onclose }} class="gear-panel float" role="dialog" aria-modal="true" aria-labelledby="gear-title" tabindex="-1" data-gear>
      <div class="gear-head">
        <h2 id="gear-title">Settings</h2>
        <button type="button" class="btn-icon gear-close" aria-label="Close settings" data-autofocus on:click={onclose}>×</button>
      </div>
      <Segmented label="How much to show" options={depths} value={options.depth} onchange={(value) => saveOptions({ depth: value as MoonOptions['depth'] })} />

      <div class="gear-body">
        <div class="gear-row"><InterfaceSwitch current="moon" /></div>
        <div class="gear-row">
          <p class="label">Look</p>
          <Segmented label="Look" options={looks} value={String(options.look)} onchange={(value) => saveOptions({ look: Number(value) as LookID })} />
          <p class="help">Keys 1, 2 and 3 on the home choose the look too.</p>
        </div>
        <div class="gear-row">
          <p class="label">Reduce motion</p>
          <Segmented label="Reduce motion" options={motion} value={still} onchange={(value) => saveOptions({ still: value === 'system' ? null : value === 'on' })} />
          <p class="help">A still moon, and pages that fade in. System follows the setting of the device.</p>
        </div>
        <div class="gear-row gear-inline">
          <div><p class="label">Plain view</p><p class="help">No 3D, for old or battery-powered devices.</p></div>
          <Switch label="Plain view" checked={options.plain} onchange={(checked) => saveOptions({ plain: checked })} />
        </div>

        {#if options.depth === 'advanced'}
          <h3 class="gear-group">More about Moon mode</h3>
          <div class="gear-row">
            <p class="label">Colour of the little moons in {lookNames[options.look]}</p>
            <Segmented label="Colour of the little moons" options={colours} value={colour} onchange={(value) => saveOptions({ colour: { ...options.colour, [options.look]: value as ColourLevel } })} />
          </div>
          <div class="gear-row">
            <p class="label">Carving</p>
            <Segmented label="Carving" options={carvings} value={options.carve} onchange={(value) => saveOptions({ carve: value as MoonOptions['carve'] })} />
            <p class="help">How deep the icons are cut.</p>
          </div>
          <div class="gear-row">
            <p class="label">Light</p>
            <Segmented label="Light" options={lights} value={options.light} onchange={(value) => saveOptions({ light: value as MoonOptions['light'] })} />
            <p class="help">Where the sun stands.</p>
          </div>
          <div class="gear-row">
            <p class="label">Speed of the transmission</p>
            <Segmented label="Speed of the transmission" options={speeds} value={options.speed} onchange={(value) => saveOptions({ speed: value as PaceID })} />
            <p class="help">How fast a page arrives.</p>
          </div>
          <div class="gear-row gear-inline">
            <p class="label">The pointer turns the orbit</p>
            <Switch label="The pointer turns the orbit" checked={options.nudge} onchange={(checked) => saveOptions({ nudge: checked })} />
          </div>
        {/if}

        <a class="link gear-all" href="#settings" on:click={onclose}>All settings</a>
      </div>
      <p class="help gear-credits">Moon images: NASA's Scientific Visualization Studio, Ernie Wright (USRA), Noah Petro (NASA/GSFC). 3D by three.js (MIT).</p>
    </div>
  </div>
{/if}

<style>
  .gear-scrim { position: fixed; inset: 0; z-index: 60; display: grid; place-items: end start; padding: 16px; background: color-mix(in srgb, var(--color-ink-950) 60%, transparent); overflow-y: auto; }
  .gear-panel { box-sizing: border-box; width: min(100%, 420px); max-height: calc(100dvh - 32px); overflow-y: auto; padding: 16px; outline: none; font-size: 14px; }
  .gear-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 12px; }
  .gear-head h2 { margin: 0; font-size: 20px; font-weight: 600; }
  .gear-close { width: 44px; height: 44px; font-size: 24px; line-height: 1; }
  .gear-body { display: grid; gap: 16px; margin-top: 16px; }
  .gear-row { display: grid; gap: 8px; min-width: 0; }
  .gear-inline { grid-template-columns: minmax(0, 1fr) auto; align-items: center; }
  .gear-group { margin: 8px 0 0; padding-top: 16px; border-top: 1px solid var(--color-line); font-size: 16px; font-weight: 600; }
  .gear-panel :global(.seg) { display: flex; flex-wrap: wrap; }
  .gear-panel :global(.seg-item) { flex: 1 1 0; justify-content: center; min-height: 44px; font-size: 14px; }
  .gear-panel :global(.h-control) { min-height: 44px; }
  .gear-all { display: inline-flex; align-items: center; min-height: 44px; font-size: 14px; }
  .gear-credits { margin: 16px 0 0; font-size: 12px; overflow-wrap: anywhere; }
</style>
