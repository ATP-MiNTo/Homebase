import type { ReactNode } from 'react';
import styles from './Layout.module.css';

export function Page({ header, children }: { header: ReactNode; children: ReactNode }) {
  return (
    <div className={styles.page}>
      <header className={styles.header}>{header}</header>
      <main className={styles.main}>{children}</main>
    </div>
  );
}

export function Toolbar({ title, children }: { title: ReactNode; children?: ReactNode }) {
  return (
    <div className={styles.toolbar}>
      <h1 className={styles.brand}>{title}</h1>
      <nav className={styles.nav}>{children}</nav>
    </div>
  );
}

export function Stack({ children }: { children: ReactNode }) {
  return <div className={styles.stack}>{children}</div>;
}

export function Row({ children }: { children: ReactNode }) {
  return <div className={styles.row}>{children}</div>;
}

export function Meta({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className={styles.meta}>
      <span className={styles.metaLabel}>{label}</span>
      <span className={styles.metaValue}>{children}</span>
    </div>
  );
}

export function Code({ children }: { children: ReactNode }) {
  return <code className={styles.code}>{children}</code>;
}

/** A plain list of rows, each with its content and actions spread apart. */
export function List({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ul className={styles.list} aria-label={label}>
      {children}
    </ul>
  );
}

export function ListItem({ children }: { children: ReactNode }) {
  return <li className={styles.item}>{children}</li>;
}
