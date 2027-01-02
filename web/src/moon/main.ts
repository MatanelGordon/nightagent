// The entry of Moon mode, loaded by src/main.ts only when it is chosen.
import { mount } from 'svelte';
import MoonApp from './MoonApp.svelte';
import './moon.css';

export function mountMoon(target: HTMLElement): void {
  mount(MoonApp, { target });
}
