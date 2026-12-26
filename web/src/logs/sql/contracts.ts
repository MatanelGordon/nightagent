import type { LogsDB, LogsPageHooks } from '../engine';

export type Position = { lineNumber: number; column: number };
export type Selection = { isEmpty(): boolean };
export type MonacoModel = {
  getValue(): string;
  setValue(value: string): void;
  getValueInRange(selection: Selection): string;
  getFullModelRange(): unknown;
  getPositionAt(offset: number): Position;
};
export type MonacoEditor = {
  getModel(): MonacoModel;
  getSelection(): Selection | null;
  setSelection(selection: unknown): void;
  executeEdits(source: string, edits: unknown[]): void;
  pushUndoStop(): void;
  revealPosition(position: Position): void;
  addCommand(key: number, handler: () => void): void;
  trigger(source: string, action: string, payload: object): void;
  focus(): void;
  dispose(): void;
};
export type Monaco = {
  KeyMod: { CtrlCmd: number; WinCtrl: number };
  KeyCode: { Enter: number };
  Selection: new (a: number, b: number, c: number, d: number) => unknown;
  editor: {
    create(element: HTMLElement, options: Record<string, unknown>): MonacoEditor;
    remeasureFonts?(): void;
    getModelMarkers?(filter: { owner: string }): Array<Record<string, unknown>>;
  };
  languages: Record<string, unknown>;
  MarkerSeverity: { Error: number };
};
export type MonacoLoader = () => Promise<Monaco>;

export type SqlTabProps = {
  db: LogsDB;
  page: LogsPageHooks;
  active?: boolean;
  compact?: boolean;
  persist?: boolean;
  loadMonaco?: MonacoLoader;
  onshowlist?: (sql: string) => void;
  onopenrow?: (id: number) => void;
  onactivate?: () => void;
};
