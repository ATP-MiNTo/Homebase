import { useCallback, useEffect, useState } from 'react';
import {
  ApiError,
  launchOpenTarget,
  openSession,
  takeOAuthFinish,
  type OAuthFinish as FinishParams,
} from './api/client';
import type { Session } from './api/types';
import { Home } from './screens/Home';
import { OAuthFinish } from './screens/OAuthFinish';
import { Notice, Page, Toolbar } from './ui';

type Boot =
  { kind: 'loading' } | { kind: 'ready'; session: Session } | { kind: 'error'; message: string };

let opening: Promise<Session> | null = null;
let finish: FinishParams | null | undefined;

/** GitHub's answer, read once per page load. */
function finishOnce(): FinishParams | null {
  if (finish === undefined) finish = takeOAuthFinish();
  return finish;
}

/** Opens the session once per page load, even under StrictMode's double effects. */
function sessionOnce(): Promise<Session> {
  opening ??= openSession();
  return opening;
}

export function App() {
  const [boot, setBoot] = useState<Boot>({ kind: 'loading' });
  const [oauth, setOAuth] = useState(finishOnce);
  const [notice, setNotice] = useState<{ message: string; failed: boolean } | null>(null);
  const onFinished = useCallback((message: string, failed: boolean) => {
    setOAuth(null);
    setNotice({ message, failed });
  }, []);
  useEffect(() => {
    sessionOnce().then(
      (session) => setBoot({ kind: 'ready', session }),
      (err: unknown) => {
        const message =
          err instanceof ApiError && (err.status === 401 || err.code === 'invalid_launch_token')
            ? 'This browser is not signed in to HomeBase. Start HomeBase again from its start script to open a new session.'
            : 'HomeBase did not answer. Check that it is running.';
        setBoot({ kind: 'error', message });
      },
    );
  }, []);

  if (boot.kind === 'loading') return null;
  if (boot.kind === 'error') {
    return (
      <Page header={<Toolbar title="HomeBase" />}>
        <Notice tone="danger">{boot.message}</Notice>
      </Page>
    );
  }
  if (oauth) return <OAuthFinish params={oauth} onDone={onFinished} />;
  return (
    <Home
      version={boot.session.version}
      notice={notice?.message}
      noticeFailed={notice?.failed}
      openNotifications={launchOpenTarget() === 'notifications'}
    />
  );
}
