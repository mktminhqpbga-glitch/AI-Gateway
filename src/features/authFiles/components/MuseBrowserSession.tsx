import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { Button } from '@/components/ui/Button';
import { apiClient } from '@/services/api/client';
import styles from './MuseBrowserSession.module.scss';

type MuseLoginStatus = {
  state: string;
};

const KNOWN_STATES = new Set([
  'idle', 'queued', 'opening', 'open', 'closed', 'failed', 'verifying', 'ready',
  'needs_login', 'proxy_failed', 'session_unverified', 'desktop_required',
  'unconfigured', 'worker_starting', 'worker_start_failed', 'unavailable',
]);

export const museSessionTranslationKey = (state: string) =>
  `muse_video_login.${KNOWN_STATES.has(state) ? state : 'unavailable'}`;

export function MuseBrowserSessionView({
  state,
  onManage,
}: {
  state: string;
  onManage: () => void;
}) {
  const { t } = useTranslation();
  return (
    <section className={styles.session} aria-label={t('auth_files.muse_browser_title')}>
      <div className={styles.info}>
        <strong className={styles.title}>{t('auth_files.muse_browser_title')}</strong>
        <p className={styles.description}>{t('auth_files.muse_browser_description')}</p>
        <p className={state === 'ready' ? styles.ready : styles.status} role="status">
          {t(museSessionTranslationKey(state))}
        </p>
      </div>
      <Button type="button" size="sm" variant="secondary" onClick={onManage}>
        {t('auth_files.muse_browser_manage')}
      </Button>
    </section>
  );
}

/** A browser session is not an auth JSON file and must not enter credential actions or counts. */
export function MuseBrowserSession({ connected }: { connected: boolean }) {
  const navigate = useNavigate();
  const [state, setState] = useState('checking');
  const [supported, setSupported] = useState(false);

  useEffect(() => {
    if (!connected) {
      setSupported(false);
      return;
    }
    let active = true;
    const client = apiClient.captureConnection(() => active);
    const check = async () => {
      try {
        const status = await client.get<MuseLoginStatus>('/oauth/muse-video');
        if (active) {
          setSupported(true);
          setState(status.state);
        }
      } catch (error: unknown) {
        if (!active) return;
        // Older gateways do not expose this worker endpoint.
        if ((error as { status?: number }).status === 404) {
          setSupported(false);
        } else {
          setSupported(true);
          setState('unavailable');
        }
      }
    };
    void check();
    const interval = setInterval(() => void check(), 15000);
    return () => {
      active = false;
      clearInterval(interval);
    };
  }, [connected]);

  if (!connected || !supported) return null;

  return <MuseBrowserSessionView state={state} onManage={() => navigate('/oauth')} />;
}
