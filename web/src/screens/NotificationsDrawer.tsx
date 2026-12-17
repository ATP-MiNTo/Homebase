import { useEffect, useRef } from 'react';
import { useMarkNotificationsSeen, useNotifications } from '../api/hooks';
import type { Notification } from '../api/types';
import { Drawer, List, ListItem, Notice, Stack, StatusPill } from '../ui';

export interface NotificationsDrawerProps {
  onClose: () => void;
}

function statusOf(n: Notification): { label: string; tone: 'success' | 'warning' | 'info' } {
  if (n.status === 'delivered') return { label: 'Delivered', tone: 'success' };
  return n.attempts > 0
    ? { label: 'Waiting in inbox', tone: 'warning' }
    : { label: 'Queued', tone: 'info' };
}

function detail(n: Notification): string {
  const parts = [
    `${n.from} to ${n.to}`,
    n.type,
    new Date(n.createdAt).toLocaleString(),
    n.attempts > 0 ? `${n.attempts} ${n.attempts === 1 ? 'try' : 'tries'}` : '',
    n.lastError && n.status === 'queued' ? `last error: ${n.lastError}` : '',
  ];
  return parts.filter(Boolean).join(' · ');
}

/** The delivery log of the messages apps sent each other. Read only; titles only. */
export function NotificationsDrawer({ onClose }: NotificationsDrawerProps) {
  const log = useNotifications();
  const { mutate: markSeen } = useMarkNotificationsSeen();
  // Opening the drawer clears the tray's dot. StrictMode runs effects twice in development only.
  const marked = useRef(false);
  useEffect(() => {
    if (marked.current) return;
    marked.current = true;
    markSeen();
  }, [markSeen]);
  return (
    <Drawer title="Notifications" onClose={onClose}>
      <Stack>
        <p>
          Messages between your apps, newest first. HomeBase keeps the latest 1000 delivered ones
          and drops queued ones after 7 days.
        </p>
        {log.isError ? <Notice tone="danger">{log.error.message}</Notice> : null}
        {log.data && log.data.length === 0 ? (
          <Notice tone="info">
            No messages yet. They show here when one app notifies another.
          </Notice>
        ) : null}
        {log.data && log.data.length > 0 ? (
          <List label="Messages">
            {log.data.map((n) => {
              const s = statusOf(n);
              return (
                <ListItem key={n.id}>
                  <span>
                    <strong>{n.title}</strong>
                    <br />
                    <small>{detail(n)}</small>
                  </span>
                  <StatusPill tone={s.tone} label={s.label} />
                </ListItem>
              );
            })}
          </List>
        ) : null}
      </Stack>
    </Drawer>
  );
}
