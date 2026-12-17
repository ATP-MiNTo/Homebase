import { describe, expect, it } from 'vitest';
import { startsAsDesktop, updateText, windowText } from './appStatus';
import type { App } from '../api/types';

const app = (update?: string) => ({ update }) as unknown as App;

describe('updateText', () => {
  it('says why a fetch did not update', () => {
    expect(updateText(app('skip_offline'))).toBe('Not updated: offline');
    expect(updateText(app('skip_blocked'))).toContain('SSH remote blocked');
    expect(updateText(app('skip_fetch_failed'))).toContain('git fetch failed');
    expect(updateText(app())).toBeUndefined();
  });
});

describe('desktop apps', () => {
  it('words the update outcome of a desktop run', () => {
    expect(updateText(app('desktop_app'))).toBe('Desktop app, updates itself');
  });

  it('starts as desktop only with a path and an installed build', () => {
    const a = (o: Partial<App>) => o as App;
    expect(startsAsDesktop(a({ desktop: 'p', desktopAvailable: true }))).toBe(true);
    expect(startsAsDesktop(a({ desktop: 'p', desktopAvailable: false }))).toBe(false);
    expect(startsAsDesktop(a({ desktopAvailable: true }))).toBe(false);
    expect(startsAsDesktop(a({}))).toBe(false);
  });

  it('shows the own-window line only for a running desktop run', () => {
    const a = (o: Partial<App>) => o as App;
    expect(windowText(a({ state: 'running', runMode: 'desktop' }))).toBe(
      'Running in its own window',
    );
    expect(windowText(a({ state: 'running', runMode: 'source' }))).toBeUndefined();
    expect(windowText(a({ state: 'stopped', runMode: 'desktop' }))).toBeUndefined();
  });
});
