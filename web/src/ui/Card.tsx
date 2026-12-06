import type { ReactNode } from 'react';
import styles from './Card.module.css';

export interface CardProps {
  title: ReactNode;
  subtitle?: ReactNode;
  status?: ReactNode;
  children?: ReactNode;
  actions?: ReactNode;
  labelledBy?: string;
}

export function Card({ title, subtitle, status, children, actions, labelledBy }: CardProps) {
  return (
    <article className={styles.card} aria-labelledby={labelledBy}>
      <header className={styles.header}>
        <div className={styles.titles}>
          <h3 className={styles.title} id={labelledBy}>
            {title}
          </h3>
          {subtitle ? <div className={styles.subtitle}>{subtitle}</div> : null}
        </div>
        {status}
      </header>
      {children ? <div className={styles.body}>{children}</div> : null}
      {actions ? <footer className={styles.actions}>{actions}</footer> : null}
    </article>
  );
}
