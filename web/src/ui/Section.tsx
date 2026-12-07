import { useId, type ReactNode } from 'react';
import styles from './Section.module.css';

export function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className={styles.section} aria-labelledby={id}>
      <h2 id={id} className={styles.title}>
        {title}
      </h2>
      <div className={styles.grid}>{children}</div>
    </section>
  );
}

export function Notice({ tone, children }: { tone: 'info' | 'danger'; children: ReactNode }) {
  return (
    <div
      role={tone === 'danger' ? 'alert' : 'status'}
      className={`${styles.notice} ${styles[tone]}`}
    >
      {children}
    </div>
  );
}
