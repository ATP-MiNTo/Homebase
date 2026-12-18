import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { makeQueryClient } from '../api/hooks';
import type { App } from '../api/types';
import { ApprovalDialog } from './ApprovalDialog';
import { AppCard } from './AppCard';

const base: App = {
  folder: 'illusion',
  id: 'illusion',
  name: 'Illusion',
  state: 'running',
  offerLastGood: false,
};
const actions = {
  onReview: vi.fn(),
  onStart: vi.fn(),
  onStop: vi.fn(),
  onRestart: vi.fn(),
  onDetails: vi.fn(),
};

const OWN_PROGRAM = /Can replace its own program with updates it verifies itself\./;

function dialog(app: App) {
  render(
    <QueryClientProvider client={makeQueryClient()}>
      <ApprovalDialog app={app} onClose={() => {}} />
    </QueryClientProvider>,
  );
}

describe('installing an update', () => {
  it('keeps Stop and Restart on a running app', () => {
    render(<AppCard app={base} actions={actions} />);
    expect(screen.getByRole('button', { name: 'Stop' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Restart' })).toBeInTheDocument();
  });

  it('hides Stop and Restart and says why while an install runs', () => {
    const app: App = {
      ...base,
      state: 'updating',
      message: 'Installing update 2.0',
      installing: true,
    };
    render(<AppCard app={app} actions={actions} />);
    expect(screen.queryByRole('button', { name: 'Stop' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Restart' })).not.toBeInTheDocument();
    expect(screen.getByText('Installing update 2.0')).toBeInTheDocument();
    expect(
      screen.getByText('Installing an update. It stops by itself when the install ends.'),
    ).toBeInTheDocument();
  });

  it('shows the update line in the approval only when the app opts in', () => {
    dialog({ ...base, state: 'needs_approval', desktop: 'Illusion.exe', desktopUpdate: true });
    expect(screen.getByText(OWN_PROGRAM)).toHaveTextContent(
      'HomeBase restarts it after the install.',
    );
  });

  it('has no update line without the opt-in', () => {
    dialog({ ...base, state: 'needs_approval', desktop: 'Illusion.exe' });
    expect(screen.queryByText(OWN_PROGRAM)).not.toBeInTheDocument();
  });
});
