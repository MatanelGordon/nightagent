// A step stores the id of its harness: the name of the command that ran it. The names are those of the
// presets of Settings, Harness; a command of the user's own keeps its id.
const names: Record<string, string> = { claude: 'Claude Code', codex: 'Codex', copilot: 'Copilot', pi: 'Pi' };

export function harnessName(id: string): string {
  return Object.hasOwn(names, id) ? names[id] : id;
}
