import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

describe('App', () => {
  it('asks to start again when the browser has no session', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({ code: 'unauthenticated', title: 'Unauthorized', status: 401 }),
            {
              status: 401,
              headers: { 'Content-Type': 'application/problem+json' },
            },
          ),
      ),
    );
    render(<App />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Start HomeBase again');
  });
});
