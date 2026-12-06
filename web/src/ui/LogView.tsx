import { useLayoutEffect, useRef } from 'react';
import styles from './LogView.module.css';

export interface LogViewProps {
  lines: readonly string[];
  label: string;
}

/** Live log. Sticks to the bottom while the reader is at the bottom. */
export function LogView({ lines, label }: LogViewProps) {
  const box = useRef<HTMLPreElement>(null);
  const stick = useRef(true);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [lines]);
  return (
    <pre
      ref={box}
      className={styles.log}
      aria-label={label}
      tabIndex={0}
      onScroll={(e) => {
        const el = e.currentTarget;
        stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 8;
      }}
    >
      {lines.length === 0 ? 'No output yet.' : lines.join('\n')}
    </pre>
  );
}
