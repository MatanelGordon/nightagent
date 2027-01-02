<script lang="ts">
  import { onMount } from 'svelte';
  import { requestJSON } from '../../../lib/api';
  import { getModels } from '../../../lib/models';

  export let model: string;
  export let maxRetries: string;
  export let timeout: string;
  export let workdir: string;
  export let readOnly: boolean;
  export let timeoutError: string;
  export let retriesError: string;
  export let ontimeout: () => void;
  export let onretries: () => void;

  const units = [
    { value: 'h', label: 'hours', seconds: 3600 },
    { value: 'm', label: 'minutes', seconds: 60 },
    { value: 's', label: 'seconds', seconds: 1 },
    { value: 'ms', label: 'milliseconds', seconds: 0.001 },
    { value: 'us', label: 'microseconds', seconds: 0.000001 },
    { value: 'ns', label: 'nanoseconds', seconds: 0.000000001 }
  ];

  function scalar(value: string) {
    return value.replace(/\s+#.*$/, '').replace(/^!!(?:str|int)\s+/, '').replace(/^(['"])(.*)\1$/, '$2').trim();
  }

  function timeoutParts(value: string) {
    const raw = scalar(value).replace(/[µμ]s/g, 'us');
    const parts = [...raw.matchAll(/(\d+(?:\.\d+)?|\.\d+)(ns|us|ms|s|m|h)/g)];
    if (parts.length === 1 && parts[0][0] === raw) return { amount: parts[0][1], unit: parts[0][2] };
    const seconds = parts.reduce((sum, part) => sum + Number(part[1]) * (units.find((unit) => unit.value === part[2])?.seconds ?? 0), 0);
    return { amount: seconds ? String(seconds / 60) : '', unit: 'm' };
  }

  let open = false;
  $: if (timeoutError || retriesError) open = true;
  let amount = '';
  let unit = 'm';
  let retries = '';
  let observedTimeout: string | undefined;
  let observedRetries: string | undefined;
  let defaultModel = '';
  let defaultFolder = '';
  let defaultTimeout = '';
  let defaultRetries = '';
  let models: string[] = [];
  let defaultsMissing = false;

  $: if (timeout !== observedTimeout) {
    observedTimeout = timeout;
    ({ amount, unit } = timeoutParts(timeout));
  }
  $: if (maxRetries !== observedRetries) {
    observedRetries = maxRetries;
    retries = scalar(maxRetries).replace(/_/g, '');
  }
  $: options = [...new Set([defaultModel, ...models, model].filter(Boolean))];

  function changeTimeout(value: string, suffix: string) {
    amount = value;
    unit = suffix;
    observedTimeout = timeout = value ? value + suffix : '';
    ontimeout();
  }

  function changeRetries(value: string) {
    retries = value;
    observedRetries = maxRetries = value;
    onretries();
  }

  onMount(() => {
    void requestJSON<{ values?: { harness?: Record<string, unknown>; budget?: Record<string, unknown> } }>('settings')
      .then(({ values }) => {
        defaultModel = String(values?.harness?.model ?? '');
        defaultFolder = String(values?.harness?.workdir ?? '');
        defaultTimeout = String(values?.harness?.timeout ?? '');
        if (!timeout && !amount && defaultTimeout) unit = timeoutParts(defaultTimeout).unit;
        defaultRetries = String(values?.budget?.max_retries ?? '');
      }).catch(() => { defaultsMissing = true; });
    void getModels().then((list) => {
      models = (list.items ?? []).map((item) => String(item.fields.model ?? '')).filter(Boolean);
    }).catch(() => { /* The saved model remains selectable. */ });
  });
</script>

<details class="rounded-panel border border-line p-3" bind:open>
  <summary class="cursor-pointer font-medium">Options</summary>
  {#if defaultsMissing}<p class="mt-2 text-xs text-warn" role="status">The defaults could not be read. An empty field still uses its default.</p>{/if}
  <div class="mt-3 grid gap-3 tab:grid-cols-2">
    <label class="field"><span class="label">Model</span><select class="input mt-1 font-mono" disabled={readOnly} bind:value={model}>
      <option value="">{defaultModel ? `Default (${defaultModel})` : 'Default'}</option>
      {#each options as option}<option value={option}>{option}</option>{/each}
    </select></label>
    <div class="field">
      <label class="label" for="prompt-retries">Max retries</label>
      <div class="mt-1 flex items-center gap-2"><input id="prompt-retries" class="input font-mono" type="number" min="0" step="1" readonly={readOnly} value={retries} placeholder={defaultRetries} on:input={(event) => changeRetries(event.currentTarget.value)} aria-invalid={retriesError ? 'true' : undefined} aria-describedby={retriesError ? 'prompt-retries-error' : undefined}><span class="text-xs text-muted">retries</span></div>
      {#if retriesError}<p id="prompt-retries-error" class="mt-1 text-xs text-bad" role="alert">{retriesError}</p>{/if}
    </div>
    <div class="field">
      <label class="label" for="prompt-timeout">Timeout</label>
      <div class="mt-1 flex gap-2">
        <input id="prompt-timeout" class="input min-w-0 font-mono" type="number" min="0" step="any" readonly={readOnly} value={amount} placeholder={defaultTimeout && timeoutParts(defaultTimeout).unit === unit ? timeoutParts(defaultTimeout).amount : ''} on:input={(event) => changeTimeout(event.currentTarget.value, unit)} aria-invalid={timeoutError ? 'true' : undefined} aria-describedby={timeoutError ? 'prompt-timeout-error' : undefined}>
        <select class="input w-auto" aria-label="Timeout unit" disabled={readOnly} value={unit} on:change={(event) => changeTimeout(amount, event.currentTarget.value)}>{#each units as option}<option value={option.value}>{option.label}</option>{/each}</select>
      </div>
      {#if timeoutError}<p id="prompt-timeout-error" class="mt-1 text-xs text-bad" role="alert">{timeoutError}</p>{/if}
    </div>
    <label class="field"><span class="label">Working folder</span><input class="input mt-1 font-mono" readonly={readOnly} bind:value={workdir} placeholder={defaultFolder}></label>
  </div>
</details>
