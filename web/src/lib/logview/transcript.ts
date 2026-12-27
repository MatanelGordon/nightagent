type Part = { type?: string; text?: string; name?: string; content?: Content; is_error?: boolean };
type Content = string | Part[] | undefined;

// What the harnesses say about their own work. The transcript leaves it out; Raw shows it.
const quiet = new Set([
  // Claude
  'system', 'rate_limit_event', 'stream_event',
  // Codex
  'thread.started', 'turn.started', 'turn.completed', 'item.started', 'item.updated',
  // Copilot
  'session.start', 'session.resume', 'session.custom_agents_updated', 'session.skills_loaded', 'session.mcp_servers_loaded',
  'session.tools_updated', 'session.background_tasks_changed', 'session.usage_checkpoint', 'session.compaction_complete',
  'instruction.update', 'user.message', 'assistant.turn_start', 'assistant.turn_end', 'assistant.idle',
  'model.call_start', 'model.call_finished', 'model.call_final_result', 'tool.shell_output',
  // Pi
  'session', 'agent_start', 'agent_end', 'agent_settled', 'turn_start', 'turn_end', 'message_start', 'message_update',
  'tool_execution_start', 'tool_execution_update', 'auto_retry_start', 'auto_retry_end', 'auto_compaction_end'
]);

const plain = (content: Content) => typeof content === 'string' ? content : (content ?? []).map((part) => part.text ?? '').join('\n');

function toolResult(content: Content, failed: boolean): string {
  const first = plain(content).split('\n').find((line) => line.trim())?.trim() ?? 'no output';
  return `${failed ? 'Tool error' : 'Tool result'}: ${first}`;
}

function spoken(content: Content): string {
  if (typeof content === 'string') return content;
  return (content ?? []).map((part) => part.type === 'text' ? part.text : part.name ? `Tool: ${part.name}` : '').filter(Boolean).join('\n');
}

function codexItem(item: any): string | undefined {
  if (typeof item?.text === 'string') return item.text;
  if (typeof item?.command === 'string') return `$ ${item.command}\n${item.aggregated_output ?? ''}`.trimEnd();
  if (item?.type === 'file_change') return item.changes.map((change: { kind: string; path: string }) => `File ${change.kind}: ${change.path}`).join('\n');
  if (item?.type === 'error') return `Error: ${item.message}`;
}

// The text of one record, '' for one that has nothing to read, or undefined for one that is not known.
function recordText(record: any): string | undefined {
  if (quiet.has(record.type)) return '';
  switch (record.type) {
    case 'assistant': return spoken(record.message.content);
    case 'user': {
      const content: Content = record.message.content;
      return typeof content === 'string' ? '' : content?.filter((part) => part.type === 'tool_result').map((part) => toolResult(part.content, !!part.is_error)).join('\n');
    }
    case 'result':
      if (typeof record.result === 'string') return record.result;
      if (record.subtype) return `Ended: ${record.subtype.replaceAll('_', ' ')}`;
      return record.exitCode ? `Ended with exit code ${record.exitCode}` : record.exitCode === 0 ? '' : undefined;
    case 'item.completed': return codexItem(record.item);
    case 'error': return record.message && `Error: ${record.message}`;
    case 'turn.failed': return record.error?.message && `Error: ${record.error.message}`;
    case 'assistant.message': return record.data.content;
    case 'session.error': return record.data?.message && `Error: ${record.data.message}`;
    case 'tool.execution_start': return `Tool: ${record.data.toolName}`;
    case 'tool.execution_complete': return toolResult(record.data.result?.content ?? record.data.error?.message, !record.data.success);
    case 'message_end':
      if (record.message.role !== 'assistant') return '';
      return [spoken(record.message.content), record.message.errorMessage && `Error: ${record.message.errorMessage}`].filter(Boolean).join('\n');
    case 'tool_execution_end': return toolResult(record.result?.content, !!record.isError);
  }
}

export function transcriptLine(line: string): string {
  try {
    const record = JSON.parse(line);
    const text = record && typeof record === 'object' ? recordText(record) : line;
    return typeof text === 'string' ? text : line;
  } catch { return line; }
}
