import { describe, expect, it } from 'vitest';
import { updateText } from './appStatus';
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
