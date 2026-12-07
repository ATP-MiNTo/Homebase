import { useState, type FormEvent } from 'react';
import { useAccounts, useSavePAT, useSaveSetup, useSetup, useSignOut } from '../api/hooks';
import type { Setup } from '../api/types';
import { Button, ButtonLink, Code, Meta, Notice, Row, Stack, TextField } from '../ui';

function SetupForm({ setup }: { setup: Setup }) {
  const save = useSaveSetup();
  const [clientId, setClientId] = useState(setup.clientId ?? '');
  const [clientSecret, setClientSecret] = useState('');
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ clientId, clientSecret }, { onSuccess: () => setClientSecret('') });
  };
  return (
    <form onSubmit={onSubmit}>
      <Stack>
        <span>
          Create a GitHub App with read-only Contents and Metadata permissions and this callback
          URL, then enter its client ID and a client secret.
        </span>
        <Meta label="Callback URL">
          <Code>{setup.callbackUrl}</Code>
        </Meta>
        <TextField
          label="Client ID"
          value={clientId}
          onChange={(e) => setClientId(e.target.value)}
          spellCheck={false}
          autoComplete="off"
        />
        <TextField
          label="Client secret"
          type="password"
          hint={setup.configured ? 'Stored. Enter a new one to replace it.' : undefined}
          value={clientSecret}
          onChange={(e) => setClientSecret(e.target.value)}
          autoComplete="off"
        />
        <Row>
          <Button
            type="submit"
            disabled={save.isPending || clientId.trim() === '' || clientSecret.trim() === ''}
          >
            Save GitHub App
          </Button>
        </Row>
        {save.isError ? <Notice tone="danger">{save.error.message}</Notice> : null}
      </Stack>
    </form>
  );
}

function TokenForm() {
  const save = useSavePAT();
  const [token, setToken] = useState('');
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(token.trim(), { onSuccess: () => setToken('') });
  };
  return (
    <form onSubmit={onSubmit}>
      <Stack>
        <TextField
          label="Or use a personal access token"
          hint="A classic token needs the repo scope. A fine-grained token sees only the repositories it was given."
          type="password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          autoComplete="off"
        />
        <Row>
          <Button type="submit" disabled={save.isPending || token.trim().length < 20}>
            Save token
          </Button>
        </Row>
        {save.isError ? <Notice tone="danger">{save.error.message}</Notice> : null}
      </Stack>
    </form>
  );
}

/** GitHub setup and sign-in, inside the Settings drawer. */
export function GitHubSettings() {
  const setup = useSetup();
  const accounts = useAccounts();
  const signOut = useSignOut();
  const gh = accounts.data?.github;
  if (setup.isError) return <Notice tone="danger">{setup.error.message}</Notice>;
  if (!setup.data || !gh) return null;
  return (
    <Stack>
      {gh.connected ? (
        <Row>
          <span>
            Signed in to GitHub as <strong>{gh.login}</strong>
            {gh.method === 'pat' ? ' with a personal access token' : ''}.
          </span>
          <Button variant="danger" onClick={() => signOut.mutate()} disabled={signOut.isPending}>
            Sign out of GitHub
          </Button>
        </Row>
      ) : (
        <>
          {gh.login ? (
            <Notice tone="danger">
              GitHub no longer accepts the sign-in of {gh.login}. Sign in again.
            </Notice>
          ) : (
            <span>
              Sign in to list your repositories in Add from GitHub. Without it, clones and updates
              use your own git credentials.
            </span>
          )}
          {setup.data.configured ? (
            <Row>
              <ButtonLink variant="primary" href="/oauth/github/start">
                Sign in with GitHub
              </ButtonLink>
            </Row>
          ) : null}
          <TokenForm />
        </>
      )}
      <SetupForm key={setup.data.clientId ?? ''} setup={setup.data} />
    </Stack>
  );
}
