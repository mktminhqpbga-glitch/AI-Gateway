import { useEffect, useState } from 'react';
import { notifyAuthFilesChanged } from '@/features/authFiles/authFilesEvents';
import { authFilesApi } from '@/services/api';

export function useMuseVideoConnection(apiBase: string): boolean {
  const [connection, setConnection] = useState<{ apiBase: string; ready: boolean }>();

  useEffect(() => {
    if (!apiBase) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    let lastReady: boolean | undefined;

    const poll = async () => {
      let ready = false;
      try {
        const response = await authFilesApi.list({ name: 'muse-web-video' });
        ready = response.files.some(
          (file) =>
            file.name === 'muse-web-video' &&
            file.provider === 'muse-web' &&
            file.status === 'active'
        );
      } catch {
        // A failed read cannot confirm the connection.
      }
      if (!active) return;
      if (ready !== lastReady) {
        setConnection({ apiBase, ready });
        if (lastReady !== undefined || ready) notifyAuthFilesChanged();
        lastReady = ready;
      }
      timer = setTimeout(() => void poll(), 3000);
    };

    void poll();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [apiBase]);

  return connection?.apiBase === apiBase && connection.ready;
}
