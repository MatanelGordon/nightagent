import { createChatLoop } from './chat-loop';
import { createLogsDatabase, installLogsDB, type LogsDatabaseOptions } from './database';
import { createLogsPageHooks, installLogsPage } from './page-hooks';
import { sqliteLanguage } from './sqlite-language';
import type { LogsPart } from './types';

export function createLogsEngine(options: LogsDatabaseOptions & { browser?: Window } = {}) {
  const browser = options.browser || window;
  const db = createLogsDatabase(options);
  const page = createLogsPageHooks(db);
  page.register('sqlite', sqliteLanguage as unknown as LogsPart);
  installLogsDB(db, browser);
  installLogsPage(page, browser);
  return { db, page, chat: createChatLoop({ db, page, fetcher: options.fetcher, baseURI: options.baseURI }) };
}
