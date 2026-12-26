import { mount } from 'svelte';
import App from './App.svelte';
import './app.css';
import { matchBrowserFrame } from './lib/theme';

const target = document.getElementById('app');
if (!target) throw new Error('NightAgent UI mount point is missing');

matchBrowserFrame();
mount(App, { target });
