import type { SSEEvent, SSEOptions } from '../api';

export type LogConnector = (endpoint: string, options: SSEOptions) => AsyncIterable<SSEEvent>;
