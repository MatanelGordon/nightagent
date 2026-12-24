import { mount } from 'svelte';
import App from './App.svelte';
import './app.css';

const target = document.getElementById('app');
if (!target) throw new Error('NightAgent UI mount point is missing');

mount(App, { target });
