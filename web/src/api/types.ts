import type { components } from './schema';

type S = components['schemas'];
export type App = S['App'];
export type AppList = S['AppList'];
export type AppState = S['AppState'];
export type UpdateOutcome = S['UpdateOutcome'];
export type Run = S['Run'];
export type Orphan = S['Orphan'];
export type Tool = S['Tool'];
export type Settings = S['Settings'];
export type SettingsState = S['SettingsState'];
export type LoginItem = S['LoginItem'];
export type Setup = S['Setup'];
export type Accounts = S['Accounts'];
export type Repo = S['Repo'];
export type Notification = S['Notification'];
export type AppNotifications = S['AppNotifications'];
export type Problem = S['Problem'];
export type Session = S['Session'];

/** Server-Sent Events, as written by server/internal/events. */
export interface AppsEvent {
  version: number;
}
export interface AppStatusEvent {
  version: number;
  app: App;
}
export interface LogEvent {
  id: string;
  lines: string[];
  reset?: boolean;
}
export interface CloneEvent {
  line?: string;
  done?: boolean;
  error?: string;
  folder?: string;
}
export interface NotificationEvent {
  /** How many messages were stored or changed status. */
  count: number;
}
