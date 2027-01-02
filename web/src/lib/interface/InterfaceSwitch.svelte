<script lang="ts">
  // Classic or Moon. It lives here and not in src/moon/ because the classic Settings page shows it too.
  import Segmented from '../ui/Segmented.svelte';
  import { switchInterface, type Interface } from './index';

  export let current: Interface;
  // browser: the window that remembers and navigates; tests pass a fake one.
  export let browser: Window | undefined = undefined;

  const choices = [{ value: 'classic', label: 'Classic' }, { value: 'moon', label: 'Moon' }];
  // A full page load follows, so the choice is not shown as changed here.
  const choose = (next: string) => { if (next !== current) switchInterface(next as Interface, browser); };
</script>

<div data-interface-switch>
  <p class="label" id="interface-label">Interface</p>
  <div class="mt-2"><Segmented label="Interface" options={choices} value={current} describedby="interface-help" onchange={choose} /></div>
  <p class="help mt-2" id="interface-help">Moon mode shows the pages as moons around the moon. Choosing one loads the page again. The choice is remembered in this browser only.</p>
</div>
