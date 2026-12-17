import { useEffect, useId, useRef, useState } from 'react';
import styles from './Slider.module.css';

export interface SliderProps {
  label: string;
  hint?: string;
  /** The values to choose from, in order. */
  stops: number[];
  value: number;
  format: (value: number) => string;
  /** Called with the chosen stop when the user lets go or a key press ends, not while dragging. */
  onCommit: (value: number) => void;
  disabled?: boolean;
}

/** A slider over a list of stops. The native range input moves over the index of the stops. */
export function Slider({ label, hint, stops, value, format, onCommit, disabled }: SliderProps) {
  const id = useId();
  const hintId = hint ? `${id}-hint` : undefined;
  const input = useRef<HTMLInputElement>(null);
  const indexOf = (v: number) => Math.max(0, stops.indexOf(v));
  const [seen, setSeen] = useState(value);
  const [index, setIndex] = useState(() => indexOf(value));
  // A new value from outside moves the thumb; dragging only moves it locally.
  if (seen !== value) {
    setSeen(value);
    setIndex(indexOf(value));
  }

  // React maps onChange to the input event, which fires while dragging. The change event fires on
  // release and on a key press, so that is where the choice is committed.
  const commit = useRef(onCommit);
  const stopsRef = useRef(stops);
  useEffect(() => {
    commit.current = onCommit;
    stopsRef.current = stops;
  });
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    const onChange = () => {
      const v = stopsRef.current[Number(el.value)];
      if (v !== undefined) commit.current(v);
    };
    el.addEventListener('change', onChange);
    return () => el.removeEventListener('change', onChange);
  }, []);

  const shown = format(stops[index] ?? value);
  return (
    <div className={styles.field}>
      <label htmlFor={id} className={styles.label}>
        {label}
      </label>
      <output htmlFor={id} className={styles.value}>
        {shown}
      </output>
      <input
        ref={input}
        id={id}
        type="range"
        className={styles.range}
        min={0}
        max={stops.length - 1}
        step={1}
        value={index}
        disabled={disabled}
        aria-valuetext={shown}
        aria-describedby={hintId}
        onChange={(e) => setIndex(Number(e.target.value))}
      />
      <div className={styles.ticks} aria-hidden="true">
        {stops.map((s) => (
          <span key={s} className={styles.tick} />
        ))}
      </div>
      {hint ? (
        <div id={hintId} className={styles.hint}>
          {hint}
        </div>
      ) : null}
    </div>
  );
}
