export function transcriptLine(line: string): string {
  try {
    const record = JSON.parse(line);
    if (!record || typeof record !== 'object') return line;
    if (record.type === 'assistant' || (record.type === 'message_end' && record.message?.role === 'assistant')) {
      const content = record.message?.content;
      if (Array.isArray(content)) {
        const text = content.map((part) => part?.type === 'text' ? part.text : part?.name ? `Tool: ${part.name}` : '').filter(Boolean).join('\n');
        if (text) return text;
      }
    }
    if (record.type === 'assistant.message' && typeof record.data?.content === 'string' && record.data.content) return record.data.content;
    if (record.type === 'item.completed') {
      const item = record.item;
      if (typeof item?.text === 'string') return item.text;
      if (typeof item?.command === 'string') return `$ ${item.command}\n${item.aggregated_output ?? ''}`;
    }
    if (record.type === 'result' && typeof record.result === 'string') return record.result;
  } catch { return line; }
  return line;
}
