import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Slider } from './Slider';

const stops = [10, 30, 60];
const format = (v: number) => `${v} min`;

function setup(value = 30) {
  const onCommit = vi.fn();
  const view = render(
    <Slider
      label="Window"
      hint="A hint."
      stops={stops}
      value={value}
      format={format}
      onCommit={onCommit}
    />,
  );
  return { onCommit, slider: screen.getByRole('slider', { name: 'Window' }), view };
}

describe('Slider', () => {
  it('is a range over the stops with the formatted value as text', () => {
    const { slider } = setup();
    expect(slider).toHaveAttribute('min', '0');
    expect(slider).toHaveAttribute('max', '2');
    expect(slider).toHaveValue('1');
    expect(slider).toHaveAttribute('aria-valuetext', '30 min');
    expect(slider).toHaveAccessibleDescription('A hint.');
    expect(screen.getByText('30 min').tagName).toBe('OUTPUT');
  });

  it('shows the value while dragging and commits only on change', () => {
    const { onCommit, slider } = setup();
    fireEvent.input(slider, { target: { value: '2' } });
    expect(screen.getByText('60 min')).toBeInTheDocument();
    expect(slider).toHaveAttribute('aria-valuetext', '60 min');
    fireEvent.input(slider, { target: { value: '0' } });
    expect(screen.getByText('10 min')).toBeInTheDocument();
    expect(onCommit).not.toHaveBeenCalled();
    fireEvent.change(slider);
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(onCommit).toHaveBeenCalledWith(10);
  });

  it('follows a new value from outside', () => {
    const { slider, view } = setup();
    view.rerender(
      <Slider label="Window" stops={stops} value={60} format={format} onCommit={() => {}} />,
    );
    expect(slider).toHaveValue('2');
    expect(screen.getByText('60 min')).toBeInTheDocument();
  });

  it('starts at the first stop for a value that is not a stop', () => {
    const { slider } = setup(25);
    expect(slider).toHaveValue('0');
  });
});
