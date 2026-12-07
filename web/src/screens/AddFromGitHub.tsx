import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { ApiError } from '../api/client';
import { refreshRepos, useClone, useCloneProgress, useRepos } from '../api/hooks';
import {
  Button,
  Code,
  Drawer,
  List,
  ListItem,
  LogView,
  Notice,
  Row,
  Stack,
  TextField,
} from '../ui';

export interface AddFromGitHubProps {
  onClose: () => void;
  onOpenSettings: () => void;
}

/** Waits until typing pauses, so each keystroke does not ask HomeBase for the list. */
function useDebounced(value: string, ms: number): string {
  const [out, setOut] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setOut(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return out;
}

export function AddFromGitHub({ onClose, onOpenSettings }: AddFromGitHubProps) {
  const qc = useQueryClient();
  const [text, setText] = useState('');
  const q = useDebounced(text.trim(), 250);
  const repos = useRepos(q, true);
  const clone = useClone();
  const progress = useCloneProgress();
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState('');
  const cloning = clone.isPending || (clone.isSuccess && !progress.done);
  const notSignedIn =
    repos.error instanceof ApiError && repos.error.code === 'not_connected'
      ? repos.error.message
      : '';

  const refresh = () => {
    setRefreshing(true);
    setRefreshError('');
    refreshRepos(qc, q).then(
      () => setRefreshing(false),
      (e: unknown) => {
        setRefreshing(false);
        setRefreshError(e instanceof Error ? e.message : 'Refresh failed');
      },
    );
  };

  return (
    <Drawer title="Add from GitHub" onClose={onClose}>
      <Stack>
        {notSignedIn ? (
          <Notice tone="info">
            <Stack>
              <span>{notSignedIn}</span>
              <Row>
                <Button onClick={onOpenSettings}>Open Settings</Button>
              </Row>
            </Stack>
          </Notice>
        ) : (
          <>
            <Row>
              <TextField
                label="Search repositories"
                type="search"
                value={text}
                onChange={(e) => setText(e.target.value)}
                maxLength={100}
                spellCheck={false}
              />
              <Button onClick={refresh} disabled={refreshing}>
                Refresh
              </Button>
            </Row>
            {repos.isError ? <Notice tone="danger">{repos.error.message}</Notice> : null}
            {refreshError ? <Notice tone="danger">{refreshError}</Notice> : null}
            {clone.isError ? <Notice tone="danger">{clone.error.message}</Notice> : null}
            {progress.done && progress.error ? (
              <Notice tone="danger">{progress.error}</Notice>
            ) : null}
            {progress.done && progress.folder ? (
              <Notice tone="info">
                Cloned into <Code>{progress.folder}</Code>. It appears on the home page, ready for
                review.
              </Notice>
            ) : null}
            {cloning || progress.lines.length > 0 ? (
              <LogView lines={progress.lines} label="Clone progress" />
            ) : null}
            {repos.data && repos.data.length === 0 ? <span>No repositories match.</span> : null}
            {repos.data && repos.data.length > 0 ? (
              <List label="Repositories">
                {repos.data.map((r) => (
                  <ListItem key={`${r.owner}/${r.name}`}>
                    <span>
                      <strong>
                        {r.owner}/{r.name}
                      </strong>
                      {r.private ? ' (private)' : ''}
                      {r.description ? ` - ${r.description}` : ''}
                    </span>
                    <Button
                      disabled={cloning}
                      onClick={() => clone.mutate({ owner: r.owner, repo: r.name })}
                    >
                      Clone {r.name}
                    </Button>
                  </ListItem>
                ))}
              </List>
            ) : null}
          </>
        )}
      </Stack>
    </Drawer>
  );
}
