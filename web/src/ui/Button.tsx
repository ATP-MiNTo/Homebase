import type { ComponentProps } from 'react';
import styles from './Button.module.css';

export type ButtonVariant = 'primary' | 'secondary' | 'danger' | 'ghost';

export interface ButtonProps extends ComponentProps<'button'> {
  variant?: ButtonVariant;
}

export function Button({
  variant = 'secondary',
  className,
  type = 'button',
  ...rest
}: ButtonProps) {
  const cls = [styles.button, styles[variant], className].filter(Boolean).join(' ');
  return <button type={type} className={cls} {...rest} />;
}

export interface ButtonLinkProps extends ComponentProps<'a'> {
  variant?: ButtonVariant;
}

/** A link that looks like a button, for navigation such as opening an app. */
export function ButtonLink({ variant = 'secondary', className, ...rest }: ButtonLinkProps) {
  const cls = [styles.button, styles[variant], className].filter(Boolean).join(' ');
  return <a className={cls} {...rest} />;
}
