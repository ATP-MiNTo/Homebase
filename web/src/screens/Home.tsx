import { Notice, Page, Toolbar } from '../ui';

export interface HomeProps {
  version: string;
}

export function Home({ version }: HomeProps) {
  return (
    <Page header={<Toolbar title="HomeBase" />}>
      <Notice tone="info">No apps yet. HomeBase {version} is running.</Notice>
    </Page>
  );
}
