import { useEffect, useRef } from 'react';
import { ApiError, type OAuthFinish as Params } from '../api/client';
import { useCompleteOAuth } from '../api/hooks';
import { Notice, Page, Toolbar } from '../ui';

export interface OAuthFinishProps {
  params: Params;
  /** Called once with the sentence to show and whether it is a failure. */
  onDone: (message: string, failed: boolean) => void;
}

const REFUSED: Record<string, string> = {
  access_denied: 'GitHub sign-in was cancelled.',
  not_configured: 'Set up the GitHub App in Settings before signing in.',
  start_failed: 'HomeBase could not start the GitHub sign-in.',
};

function failure(err: unknown): string {
  if (err instanceof ApiError && err.code === 'invalid_oauth_state')
    return 'The sign-in expired or was already used. Start it again from Settings.';
  return `GitHub sign-in failed${err instanceof Error ? `: ${err.message}` : '.'}`;
}

/** Finishes a GitHub sign-in with the code GitHub sent, posted with the session. */
export function OAuthFinish({ params, onDone }: OAuthFinishProps) {
  const complete = useCompleteOAuth();
  const sent = useRef(false);
  useEffect(() => {
    if (sent.current) return;
    sent.current = true;
    const { code, state, error } = params;
    if (!state) {
      onDone(REFUSED[error ?? ''] ?? 'GitHub sign-in failed.', true);
      return;
    }
    // A refusal is still posted, so the state is spent.
    complete.mutate(error ? { state, error } : { code, state }, {
      onSuccess: () =>
        onDone(
          error ? (REFUSED[error] ?? 'GitHub sign-in failed.') : 'Signed in to GitHub.',
          !!error,
        ),
      onError: (err) =>
        onDone(error ? (REFUSED[error] ?? 'GitHub sign-in failed.') : failure(err), true),
    });
  }, [params, onDone, complete]);
  return (
    <Page header={<Toolbar title="HomeBase" />}>
      <Notice tone="info">Finishing GitHub sign-in…</Notice>
    </Page>
  );
}
