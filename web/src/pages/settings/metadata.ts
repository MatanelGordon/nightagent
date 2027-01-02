export type SettingsValues = Record<string, Record<string, unknown>>;
import type { settingsSections } from '../../lib/router';

export type SectionID = (typeof settingsSections)[number];
export type Section = { id: SectionID; title: string; description: string };

export const sections: Section[] = [
  { id: 'schedule', title: 'Working hours', description: 'When prompts start by themselves.' },
  { id: 'appearance', title: 'Appearance', description: '' },
  { id: 'budget', title: 'Budget & retries', description: 'Usage-limit waits and ordinary failure retries.' },
  { id: 'harness', title: 'Harness', description: 'The coding agent, how many prompts it runs at once, resuming and Claude Code setup.' },
  { id: 'models', title: 'LLM models', description: 'Connections used for reports, questions about activity, the Settings assistant and the MCP assistant.' },
  { id: 'logs', title: 'Activity', description: 'Retention, output limits and Ask.' },
  { id: 'recurring', title: 'Schedules', description: 'Automatic schedule scanning and script capability.' },
  { id: 'folders', title: 'Folders & history', description: 'Where NightAgent keeps prompts, answers, reports and past prompts.' },
  { id: 'server', title: 'Server', description: 'Listener, login and reverse-proxy path.' },
  { id: 'sources', title: 'Sources', description: 'Places where prompts wait: shared folders and S3 buckets.' },
  { id: 'projects', title: 'Projects', description: 'Names for folders that prompts can work in.' },
  { id: 'assistant', title: 'Assistant instructions', description: 'What the assistant is told before it proposes settings from a sentence.' },
  { id: 'mcp', title: 'Connect an AI', description: 'Let a Claude session or another MCP client see and use NightAgent, and call out when something happened.' }
];

const labels: Record<string, string> = {
  'schedule.windows': 'Hours by day', 'schedule.days': 'Weekdays', 'schedule.start': 'Start', 'schedule.stop_after': 'End', 'schedule.timezone': 'Time zone',
  'budget.patterns': 'Usage-limit messages', 'budget.exit_codes': 'Usage-limit exit codes', 'harness.dir_args': 'Folder args', 'harness.files_note': 'Files note', 'harness.output_note': 'Output note', 'report.temperature': 'Temperature',
  'budget.retry_minutes': 'Try again after', 'budget.cutoff': 'Cutoff', 'budget.max_retries': 'Max retries', 'budget.backoff': 'First retry after', 'budget.lost_session_pattern': 'Lost session message',
  'chains.max_parallel_chains': 'Prompts at once', 'chains.branch_pattern': 'Branch name', 'chains.pattern': 'Prompt file names',
  'harness.command': 'Command', 'harness.extra_args': 'Extra args', 'harness.resume_command': 'Resume command', 'harness.resume_args': 'Resume args', 'harness.model': 'Model', 'harness.timeout': 'Time per attempt', 'harness.workdir': 'Working folder', 'harness.output_dir': 'Output folder', 'harness.output_per_step': 'A folder for each prompt', 'harness.night_note': 'Night note', 'harness.continue_prompt': 'Continue message',
  'claude.settings_wanted': 'Wanted settings', 'claude.settings_prompt': 'Merge instructions',
  'report.url': 'Server URL', 'report.model': 'Model', 'report.token': 'Token', 'report.context_window': 'Context window', 'report.reasoning_effort': 'Reasoning effort', 'report.reserved_output': 'Reserved output', 'report.request_timeout': 'Request timeout', 'report.retry_interval': 'Retry a failed report after', 'report.parallel': 'Reports at the same time', 'report.chars_per_token': 'Characters per token', 'report.map_template': 'Part summary', 'report.reduce_template': 'Shorter summaries', 'report.final_template': 'Final summary', 'report.html_template': 'Report page',
  'logs.level': 'Level', 'logs.file_mb': 'Start a new file at', 'logs.keep_days': 'Keep log files for', 'logs.total_mb': 'All log files up to', 'logs.step_keep_days': 'Keep step output for', 'logs.step_max_mb': 'Output kept per attempt', 'logs.chat_context': 'Tokens per call', 'logs.chat_rounds': 'Lookups per question', 'logs.chat_template': 'Instructions',
  'recurring.enabled': 'Run schedules', 'recurring.scripts_enabled': 'Allow script schedules', 'recurring.scan_interval': 'Look for changes every',
  'folders.share': 'Data folder', 'folders.inbox': 'Inbox', 'folders.scheduled': 'Schedules', 'folders.results': 'Results', 'folders.responses': 'Reports', 'folders.archive': 'History folder', 'folders.context': 'Shared context', 'folders.logs': 'NightAgent’s logs', 'folders.projects': 'Projects folder', 'folders.snapshot': 'When a run starts', 'folders.run_id_format': 'Run names', 'folders.schedule_by_name': 'Run new inbox files by their names',
  'files.max_mb': 'Files of one prompt up to', 'files.max_count': 'Files per prompt',
  'projects.temporary_days': 'Temporary project lives for', 'projects.warn_days': 'Warn before the end', 'projects.trash_days': 'Keep in the trash for',
  'projects.min_free_gb': 'Least free space', 'projects.clone_timeout': 'Longest clone',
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
  'harness.extra_args': 'Flags added to every session, with spaces between them. Quote a flag that has a space.',
  'recurring.scripts_enabled': 'Only the host configuration may allow JavaScript schedules; this page shows its current value.',
  'folders.schedule_by_name': "On: every start runs the inbox's files, ordered by their names, as before. Off: files only wait until you add them to the queue on the Prompts page or through the API.",
  'files.max_mb': 'The most MiB that the files attached to one prompt may have together, from 1 to 1024.',
  'files.max_count': 'The most files that may be attached to one prompt, from 1 to 10000.',
  'projects.temporary_days': 'How many days without activity a new temporary project starts with, from 1 to 365. You can change it for each project.',
  'projects.warn_days': 'How many days before the end the warning starts, from 1 to 30. After the end and a whole warning the folder moves to the trash.',
  'projects.trash_days': 'How many days a project stays in the trash before its files are deleted, from 1 to 90. No effect yet: NightAgent deletes nothing in the trash.',
  'projects.min_free_gb': 'How many GB the disk of the Projects folder must keep free, from 0 to 10000. 0 switches the rule off. No effect yet: only a clone will be refused when the disk is low.',
  'projects.clone_timeout': 'The longest a clone may take, such as 10m, from 1m to 2h. No effect until NightAgent can clone.',
  'folders.projects': 'Where NightAgent makes the folders of new projects. Used after a restart. A project that NightAgent made keeps its full path, so move this folder only while it is empty, or put it back.',
  'history.keep_days': 'Days after a run ends that its prompts are kept, byte for byte, so Runs can run them again. 0 keeps them forever. Answers, reports and run pages stay.',
  'harness.join_note': 'The text put before a join step\'s prompt, with {count} and {answers}. An empty path adds no note.',
  'assistant.prompt': 'What the assistant is told before every request. Leave empty to use the shipped text. Keep the JSON response format so the assistant can read the answer.',
  'assistant.template': 'The file with the shipped instructions. Reset to default brings its text back.',
  'server.password': 'Leave the masked value unchanged to keep the saved secret.',
  'budget.retry_minutes': 'How long a prompt waits after a usage limit before it tries again. Fractions work.',
  'budget.backoff': 'The wait before the first retry of an ordinary failure, such as 15s. It doubles with each retry, up to 64 times.',
  'budget.patterns': 'Go regular expressions that recognise a usage limit in the reason the harness gives for a failure. One per line, such as (?i)usage limit|quota.',
  'budget.exit_codes': 'More exit codes of the harness that mean a usage limit. One number per line, such as 75.',
  'budget.lost_session_pattern': 'A Go regular expression for the error after which a prompt starts over in a new session. The messages of Claude Code, Codex, Copilot and Pi are always known.',
  'chains.max_parallel_chains': 'How many prompts run at the same time. The steps of a chain run one after the other.',
  'harness.resume_command': 'The whole command for a saved session, for a harness that resumes differently. When set, Command and Resume args are not used for saved sessions. One argument per line.',
  'harness.resume_args': 'Arguments that continue a saved session, added after the extra args. One per line, such as --resume and {session_id}.',
  'harness.dir_args': 'Arguments repeated once for each folder of files, shared context or project context, one per line, such as --add-dir and {dir}. Empty passes none.',
  'harness.model': 'Passed to the harness with its flag for this. Empty leaves the choice to the harness.',
  'harness.timeout': 'The longest one attempt may take, such as 25m or 2h.',
  'harness.workdir': 'The folder the harness works in. A prompt can name its own.',
  'harness.output_dir': 'Where a prompt without a project puts new files. Empty adds no note.',
  'harness.output_per_step': 'Each prompt gets its own new folder in the output folder, with a generated name.',
  'harness.night_note': 'The file with the text that {night_note} becomes.',
  'harness.continue_prompt': 'The file with the prompt that a saved session gets when it resumes.',
  'harness.output_note': 'The file with the note that names the output folder, with {output_dir} for the folder. A missing file gives the built-in text.',
  'harness.files_note': 'The file with the note put before a prompt that has files, shared context or project context and names none of them. Empty adds none.',
  'claude.settings_wanted': 'A JSON file with the Claude Code settings NightAgent wants. nightagent claude-setup merges it into the settings of Claude Code.',
  'claude.settings_prompt': 'The file with the instructions for that merge session, with {target}, {current} and {wanted}.',
  'report.url': 'The root of the server, with or without /v1.', 'report.model': 'The ID sent in requests.', 'report.token': 'The bearer secret. It stays masked.',
  'report.context_window': 'All tokens one request may use.', 'report.reserved_output': 'The most tokens of an answer. Smaller than the context window.',
  'report.reasoning_effort': 'Empty, none, minimal, low, medium, high or xhigh.', 'report.temperature': 'How random the sampling is, from 0 through 2.',
  'report.request_timeout': 'The longest one request may take, such as 2m.', 'report.chars_per_token': 'The estimate used when the server cannot count tokens.',
  'report.parallel': 'How many are written at once.', 'report.retry_interval': 'The wait before a failed report is tried again, such as 5m.',
  'report.map_template': 'The file with the prompt that summarises one part of an answer. It fills {input}.',
  'report.reduce_template': 'The file with the prompt that shortens summaries. It fills {input}.',
  'report.final_template': 'The file with the prompt that writes the last, whole text. It fills {input}.',
  'report.html_template': 'The Go html/template file that a report is shown with.',
  'logs.level': 'How much is logged: error, warn, info or debug. info is right for normal use.',
  'logs.file_mb': 'A new log file starts at this size, from 1 to 100, and every midnight.',
  'logs.keep_days': 'Log files older than this are removed. 0 removes them only by total size.',
  'logs.total_mb': 'When all log files together are larger, the oldest are removed.',
  'logs.step_keep_days': 'The output of steps is removed this long after their run. Answers and reports stay. 0 keeps it.',
  'logs.step_max_mb': 'The most that is kept of the output of one attempt. The step goes on after that. 0 means no limit.',
  'logs.chat_context': 'The most tokens one call of Ask may use, reply included, from 8000 to 32000.',
  'logs.chat_rounds': 'How many lookups the model may do for one question before it must answer, from 1 to 12.',
  'logs.chat_template': 'The file that tells Ask what to do. Keep the words in braces.',
  'recurring.enabled': 'Nothing repeats until this is on. Schedules can be written and previewed before.',
  'recurring.scan_interval': 'How often NightAgent looks for changed schedule folders, from 1s to 5m.',
  'folders.share': 'All folders below, unless one has a full path.', 'folders.inbox': 'Prompt files that are not in the queue yet.', 'folders.scheduled': 'One folder for each schedule.',
  'folders.results': 'Answers, output logs and the state of every run.', 'folders.responses': 'The generated summaries of steps and runs.', 'folders.archive': 'The copies of the prompts that ran.',
  'folders.context': 'Files that every prompt can read. Empty turns it off.', 'folders.logs': 'The log of the service.',
  'folders.snapshot': 'What happens to the prompt files at the start: move, keep or copy.',
  'folders.run_id_format': 'The Go time layout that names a run, such as 2006-01-02_1504.',
  'ui.theme': 'The look of the pages.',
  'mcp.enabled': 'Lets AI sessions such as Claude Code connect at /mcp. Needs a token.', 'mcp.read_token_sha256': 'The SHA-256 of the token that may read.',
  'mcp.write_token_sha256': 'The SHA-256 of the token that may read and change.', 'mcp.assistant': 'Offers night_ask, which answers plain words with the MCP assistant model.',
  'mcp.hooks': 'Calls an address or runs a command when something happened.', 'mcp.hook_commands': 'Lets hooks run commands as the service account. Only the configuration file or the environment can set it.',
  'server.bind': 'The address the server listens on. 0.0.0.0 lets a browser on another machine connect.', 'server.port': 'The number the server listens at.',
  'server.username': 'Set this and a password to ask for a login.', 'server.base_path': 'A path before every address, such as /nightagent, for a reverse proxy.'
};

// The settings that are lists, typed with one entry per line.
const forms: Record<string, 'lines' | 'numbers'> = {
  'budget.patterns': 'lines', 'budget.exit_codes': 'numbers', 'harness.resume_command': 'lines', 'harness.resume_args': 'lines', 'harness.dir_args': 'lines'
};
// The settings behind the closed Advanced disclosure of their section.
const advanced = new Set([
  ...Object.keys(forms), 'budget.lost_session_pattern', 'chains.pattern', 'budget.backoff', 'chains.branch_pattern',
  'harness.night_note', 'harness.continue_prompt', 'harness.join_note', 'harness.files_note', 'harness.output_note', 'claude.settings_wanted', 'claude.settings_prompt',
  'report.retry_interval', 'report.map_template', 'report.reduce_template', 'report.final_template', 'report.html_template',
  'logs.chat_context', 'logs.chat_rounds', 'logs.chat_template', 'folders.run_id_format', 'assistant.template', 'server.base_path'
]);
export const fieldKeys = Object.keys(labels);
export const formFor = (key: string) => forms[key];
export const isAdvanced = (key: string) => advanced.has(key);

// What a number counts. It is only shown beside the field: the value keeps its form in the config file.
const units: Record<string, string> = {
  'budget.retry_minutes': 'minutes', 'budget.max_retries': 'times', 'chains.max_parallel_chains': 'prompts',
  'logs.file_mb': 'MB', 'logs.total_mb': 'MB', 'logs.step_max_mb': 'MB', 'logs.keep_days': 'days', 'logs.step_keep_days': 'days',
  'logs.chat_context': 'tokens', 'logs.chat_rounds': 'lookups', 'files.max_mb': 'MiB', 'files.max_count': 'files',
  'report.parallel': 'reports', 'history.keep_days': 'days',
  'projects.temporary_days': 'days', 'projects.warn_days': 'days', 'projects.trash_days': 'days', 'projects.min_free_gb': 'GB'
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
  if (section === 'chains') return key === 'pattern' ? 'folders' : 'harness';
  if (section === 'folders' && key === 'schedule_by_name') return 'schedule';
  if (section === 'claude') return 'harness';
  if (section === 'files' || section === 'history' || section === 'projects') return 'folders';
  if (section === 'report') return 'models';
  if (section === 'ui') return 'appearance';
  return section as SectionID;
}

const modelKeys = new Set([
  'report.url', 'report.model', 'report.token', 'report.context_window', 'report.reasoning_effort',
  'report.reserved_output', 'report.temperature', 'report.request_timeout', 'report.chars_per_token'
]);

const order: Partial<Record<SectionID, string[]>> = {
  schedule: ['schedule.windows', 'schedule.days', 'schedule.start', 'schedule.stop_after', 'schedule.timezone', 'folders.schedule_by_name'],
  budget: ['budget.max_retries', 'budget.backoff', 'budget.retry_minutes', 'budget.cutoff', 'budget.exit_codes', 'budget.lost_session_pattern'],
  harness: ['harness.command', 'harness.extra_args', 'harness.model', 'harness.timeout', 'harness.workdir', 'harness.output_dir', 'harness.output_per_step', 'chains.max_parallel_chains', 'chains.branch_pattern', 'harness.resume_command', 'harness.resume_args', 'harness.dir_args', 'harness.night_note', 'harness.continue_prompt', 'harness.join_note', 'harness.files_note', 'harness.output_note', 'claude.settings_wanted', 'claude.settings_prompt'],
  models: ['report.parallel', 'report.retry_interval', 'report.map_template', 'report.reduce_template', 'report.final_template', 'report.html_template'],
  logs: ['logs.level', 'logs.file_mb', 'logs.keep_days', 'logs.total_mb', 'logs.step_max_mb', 'logs.step_keep_days', 'logs.chat_context', 'logs.chat_rounds', 'logs.chat_template'],
  recurring: ['recurring.enabled', 'recurring.scripts_enabled', 'recurring.scan_interval'],
  folders: ['chains.pattern', 'folders.run_id_format', 'files.max_mb', 'files.max_count', 'projects.temporary_days', 'projects.warn_days', 'projects.trash_days', 'projects.min_free_gb', 'projects.clone_timeout'],
  assistant: ['assistant.prompt', 'assistant.template'],
  server: ['server.bind', 'server.port', 'server.username', 'server.password', 'server.base_path']
};

// The settings that the folder rows and the history block of Folders & history show in their own way.
const folderRowKeys = new Set(['share', 'inbox', 'scheduled', 'context', 'results', 'responses', 'logs', 'archive', 'projects', 'snapshot'].map((key) => `folders.${key}`).concat('history.keep_days'));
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
