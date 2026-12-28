export type SettingsValues = Record<string, Record<string, unknown>>;
import type { settingsSections } from '../../lib/router';

export type SectionID = (typeof settingsSections)[number];
export type Section = { id: SectionID; title: string; description: string };

export const sections: Section[] = [
  { id: 'schedule', title: 'Working hours', description: 'When prompts start by themselves.' },
  { id: 'appearance', title: 'Appearance', description: '' },
  { id: 'budget', title: 'Budget & retries', description: 'Usage-limit waits and ordinary failure retries.' },
  { id: 'harness', title: 'Harness', description: 'The coding agent, resuming and Claude Code setup.' },
  { id: 'models', title: 'LLM models', description: 'Connections used for reports, questions about logs, the Settings assistant and the MCP assistant.' },
  { id: 'logs', title: 'Logs', description: 'Retention, output limits and Ask.' },
  { id: 'recurring', title: 'Recurring prompts', description: 'Automatic schedule scanning and script capability.' },
  { id: 'folders', title: 'Folders & history', description: 'Where NightAgent keeps prompts, answers, reports and past prompts.' },
  { id: 'server', title: 'Server', description: 'Listener, login and reverse-proxy path.' },
  { id: 'sources', title: 'Sources', description: 'Places where prompts wait: shared folders and S3 buckets.' },
  { id: 'assistant', title: 'Assistant instructions', description: 'What the Settings assistant is told before it proposes settings from a sentence.' },
  { id: 'mcp', title: 'Connect an AI', description: 'Let a Claude session or another MCP client see and use NightAgent, and call out when something happened.' }
];

const labels: Record<string, string> = {
  'schedule.windows': 'Hours by day', 'schedule.days': 'Weekdays', 'schedule.start': 'Start', 'schedule.stop_after': 'End', 'schedule.timezone': 'Time zone',
  'budget.retry_minutes': 'Try again after', 'budget.cutoff': 'Cutoff', 'budget.max_retries': 'Max retries', 'budget.backoff': 'First retry after', 'budget.lost_session_pattern': 'Lost session message',
  'chains.max_parallel_chains': 'Prompts at once', 'chains.branch_pattern': 'Branch name', 'chains.pattern': 'Prompt file names',
  'harness.command': 'Command', 'harness.extra_args': 'Extra args', 'harness.resume_command': 'Resume command', 'harness.resume_args': 'Resume args', 'harness.model': 'Model', 'harness.timeout': 'Time per attempt', 'harness.workdir': 'Working folder', 'harness.night_note': 'Night note', 'harness.continue_prompt': 'Continue message',
  'claude.settings_wanted': 'Wanted settings', 'claude.settings_prompt': 'Merge instructions',
  'report.url': 'Server URL', 'report.model': 'Model', 'report.token': 'Token', 'report.context_window': 'Context window', 'report.reasoning_effort': 'Reasoning effort', 'report.reserved_output': 'Reserved output', 'report.request_timeout': 'Request timeout', 'report.retry_interval': 'Retry a failed report after', 'report.parallel': 'Reports at the same time', 'report.chars_per_token': 'Characters per token', 'report.map_template': 'Part summary', 'report.reduce_template': 'Shorter summaries', 'report.final_template': 'Final summary', 'report.html_template': 'Report page',
  'logs.level': 'Level', 'logs.file_mb': 'Start a new file at', 'logs.keep_days': 'Keep log files for', 'logs.total_mb': 'All log files up to', 'logs.step_keep_days': 'Keep step output for', 'logs.step_max_mb': 'Output kept per attempt', 'logs.chat_context': 'Tokens per call', 'logs.chat_rounds': 'Lookups per question', 'logs.chat_template': 'Instructions',
  'recurring.enabled': 'Run recurring prompts', 'recurring.scripts_enabled': 'Allow script schedules', 'recurring.scan_interval': 'Look for changes every',
  'folders.share': 'Data folder', 'folders.inbox': 'Inbox', 'folders.scheduled': 'Recurring prompts', 'folders.results': 'Results', 'folders.responses': 'Reports', 'folders.archive': 'History folder', 'folders.context': 'Shared context', 'folders.logs': 'NightAgent’s logs', 'folders.snapshot': 'When a run starts', 'folders.run_id_format': 'Run names', 'folders.schedule_by_name': 'Run new inbox files by their names',
  'files.max_mb': 'Files of one prompt up to', 'files.max_count': 'Files per prompt',
  'history.keep_days': 'Keep prompt copies for', 'harness.join_note': 'Join note',
  'assistant.prompt': 'Instructions', 'assistant.template': 'Shipped instructions file', 'ui.theme': 'Theme',
  'mcp.enabled': 'Let AI sessions connect', 'mcp.read_token_sha256': 'Read token', 'mcp.write_token_sha256': 'Read and change token', 'mcp.assistant': 'Helper model', 'mcp.hooks': 'Hooks', 'mcp.hook_commands': 'Hooks may run commands',
  'server.bind': 'Listen on', 'server.port': 'Port', 'server.username': 'User name', 'server.password': 'Password', 'server.base_path': 'Base path'
};

const help: Record<string, string> = {
  'schedule.windows': 'Rows of days with their own start and end, for hours that differ by day. While there is at least one, they are the working hours, and Weekdays, Start and End are kept and not used.',
  'schedule.days': 'The days on which working hours begin.',
  'schedule.start': 'When working hours begin, on a 24-hour clock. From then on the prompts in the queue run by themselves, one after the other.',
  'schedule.stop_after': 'When working hours stop; it may be past midnight, on the next day. Empty means 24 hours. Then nothing new begins, and a step that is running may finish. Prompts still in the queue run in the next working hours.',
  'schedule.timezone': 'Working hours keep this zone, so their local times stay the same across daylight saving time.',
  'budget.max_retries': 'How many more times an ordinary failure is tried. Usage-limit waits do not count.',
  'budget.cutoff': 'When prompts still waiting for a usage limit give up and fail.',
  'chains.branch_pattern': 'NightAgent fills {branch} in prompts and notes but never creates, checks out or pushes a branch.',
  'chains.pattern': 'The legacy inbox pattern that reads step and chain from existing filenames.',
  'harness.command': 'Starts the coding agent directly, without a shell; placeholders are filled first.',
  'harness.extra_args': 'Flags added to every session. Quote words with spaces or use a JSON array.',
  'recurring.scripts_enabled': 'Only the host configuration may allow JavaScript schedules; this page shows its current value.',
  'folders.schedule_by_name': "On: every start runs the inbox's files, ordered by their names, as before. Off: files only wait until you add them to the queue on the Prompts page or through the API.",
  'files.max_mb': 'The most MiB that the files attached to one prompt may have together, from 1 to 1024.',
  'files.max_count': 'The most files that may be attached to one prompt, from 1 to 10000.',
  'history.keep_days': 'Days after a run ends that its prompts are kept, byte for byte, so Runs can run them again. 0 keeps them forever. Answers, reports and run pages stay.',
  'harness.join_note': 'The text put before a join step\'s prompt, with {count} and {answers}. An empty path adds no note.',
  'assistant.prompt': 'What the Settings assistant is told before every request. Leave empty to use the shipped text. Keep the JSON response format so the assistant can read the answer.',
  'assistant.template': 'The file with the shipped instructions. Reset to default brings its text back.',
  'server.password': 'Leave the masked value unchanged to keep the saved secret.'
};

// What a number counts. It is only shown beside the field: the value keeps its form in the config file.
const units: Record<string, string> = {
  'budget.retry_minutes': 'minutes', 'budget.max_retries': 'times', 'chains.max_parallel_chains': 'prompts',
  'logs.file_mb': 'MB', 'logs.total_mb': 'MB', 'logs.step_max_mb': 'MB', 'logs.keep_days': 'days', 'logs.step_keep_days': 'days',
  'logs.chat_context': 'tokens', 'logs.chat_rounds': 'lookups', 'files.max_mb': 'MiB', 'files.max_count': 'files',
  'report.parallel': 'reports'
};
export function unitFor(key: string) {
  return units[key] ?? '';
}
export function labelFor(key: string) {
  return labels[key] ?? key.split('.')[1].replaceAll('_', ' ').replace(/^./, (letter) => letter.toUpperCase());
}
export function helpFor(key: string) {
  return help[key];
}
/** The label of a setting with what the form says about it, for the Settings assistant. Secrets are left out. */
export function describeFor(key: string) {
  const text = help[key];
  return text ? `${labelFor(key)}. ${text}` : labelFor(key);
}
export function sectionFor(section: string, key: string): SectionID {
  if (section === 'chains') return key === 'pattern' ? 'folders' : 'schedule';
  if (section === 'folders' && key === 'schedule_by_name') return 'schedule';
  if (section === 'claude') return 'harness';
  if (section === 'files' || section === 'history') return 'folders';
  if (section === 'report') return 'models';
  if (section === 'ui') return 'appearance';
  return section as SectionID;
}

const modelKeys = new Set([
  'report.url', 'report.model', 'report.token', 'report.context_window', 'report.reasoning_effort',
  'report.reserved_output', 'report.temperature', 'report.request_timeout', 'report.chars_per_token'
]);

const order: Partial<Record<SectionID, string[]>> = {
  schedule: ['schedule.windows', 'schedule.days', 'schedule.start', 'schedule.stop_after', 'schedule.timezone', 'folders.schedule_by_name', 'chains.max_parallel_chains', 'chains.branch_pattern'],
  budget: ['budget.max_retries', 'budget.backoff', 'budget.retry_minutes', 'budget.cutoff', 'budget.exit_codes', 'budget.lost_session_pattern'],
  harness: ['harness.command', 'harness.extra_args', 'harness.resume_command', 'harness.resume_args', 'harness.model', 'harness.timeout', 'harness.workdir', 'harness.night_note', 'harness.continue_prompt', 'harness.join_note', 'claude.settings_wanted', 'claude.settings_prompt'],
  models: ['report.parallel', 'report.retry_interval', 'report.map_template', 'report.reduce_template', 'report.final_template', 'report.html_template'],
  logs: ['logs.level', 'logs.file_mb', 'logs.keep_days', 'logs.total_mb', 'logs.step_max_mb', 'logs.step_keep_days', 'logs.chat_context', 'logs.chat_rounds', 'logs.chat_template'],
  recurring: ['recurring.enabled', 'recurring.scripts_enabled', 'recurring.scan_interval'],
  folders: ['chains.pattern', 'folders.run_id_format', 'files.max_mb', 'files.max_count'],
  assistant: ['assistant.prompt', 'assistant.template'],
  server: ['server.bind', 'server.port', 'server.username', 'server.password', 'server.base_path']
};

// The settings that the folder rows and the history block of Folders & history show in their own way.
const folderRowKeys = new Set(['share', 'inbox', 'scheduled', 'context', 'results', 'responses', 'logs', 'archive', 'snapshot'].map((key) => `folders.${key}`).concat('history.keep_days'));
export function plainKeysFor(values: SettingsValues, section: SectionID) {
  return keysFor(values, section).filter((key) => !folderRowKeys.has(key));
}

export function keysFor(values: SettingsValues, section: SectionID) {
  const result: string[] = [];
  for (const [group, items] of Object.entries(values)) for (const key of Object.keys(items)) {
    const full = `${group}.${key}`;
    if (sectionFor(group, key) === section && !modelKeys.has(full)) result.push(full);
  }
  const preferred = order[section] ?? [];
  return result.sort((left, right) => {
    const a = preferred.indexOf(left), b = preferred.indexOf(right);
    return (a < 0 ? preferred.length : a) - (b < 0 ? preferred.length : b) || left.localeCompare(right);
  });
}
