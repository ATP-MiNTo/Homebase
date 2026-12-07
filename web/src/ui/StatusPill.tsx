import styles from './StatusPill.module.css';

export type Tone = 'neutral' | 'info' | 'success' | 'warning' | 'danger';

export function StatusPill({ tone, label }: { tone: Tone; label: string }) {
  return <span className={`${styles.pill} ${styles[tone]}`}>{label}</span>;
}
