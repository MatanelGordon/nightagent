<script lang="ts">import ScheduleEditor from './ScheduleEditor.svelte'; import { scheduleIDFromHash } from './api'; export let title = 'Edit schedule'; const id = scheduleIDFromHash();</script>
<section data-route="schedule-edit" aria-label={title}><ScheduleEditor mode="edit" scheduleID={id} /></section>
