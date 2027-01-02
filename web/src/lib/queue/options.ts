// The checks of a prompt's timeout and max_retries, as NightAgent makes them before it saves a prompt.

// scalar is the value of an option without its comment; null is no value.
function scalar(value: string) {
  const text = value.replace(/\s+#.*$/, '').trim();
  return /^(null|~)$/i.test(text) ? '' : text;
}

export function timeoutProblem(value: string) {
  const duration = scalar(value).replace(/^(['"])(.*)\1$/, '$2');
  if (!duration) return '';
  return /^(?:\+)?(?:(?:\d+(?:\.\d*)?|\.\d+)(?:ns|us|µs|μs|ms|s|m|h))+$/.test(duration) && /[1-9]/.test(duration)
    ? '' : 'Timeout must be a positive duration, such as 25m or 1h15m.';
}

// A quoted number is text to NightAgent, so it is refused.
export function retriesProblem(value: string) {
  const count = scalar(value);
  const number = Number(count.replace(/_/g, ''));
  return (!count || /\d/.test(count)) && Number.isInteger(number) && number >= 0 ? '' : 'Max retries must be zero or a positive whole number.';
}

// optionsProblem is the first of the two in the front matter of a whole prompt, or nothing.
export function optionsProblem(prompt: string) {
  const front = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/.exec(prompt)?.[1] ?? '';
  const option = (key: string) => new RegExp(`^${key}:[ \\t]*(.*)$`, 'm').exec(front)?.[1]?.trim() ?? '';
  return timeoutProblem(option('timeout')) || retriesProblem(option('max_retries'));
}
