import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Modal } from '@/components/ui/Modal';
import { apiClient } from '@/services/api';
import styles from './OAuthFlowDialog.module.scss';

const endpoint = '/oauth/muse-video';
const setupGuide =
  'https://github.com/mktminhqpbga-glitch/AI-Gateway/blob/work/plugins/muse-video/README.md';

type LoginState =
  | 'idle'
  | 'queued'
  | 'opening'
  | 'open'
  | 'closed'
  | 'failed'
  | 'verifying'
  | 'ready'
  | 'needs_login'
  | 'proxy_failed'
  | 'session_unverified'
  | 'unconfigured'
  | 'unavailable'
  | 'local_only';
type LoginStatus = { state: LoginState };

export function MuseVideoLoginDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const [status, setStatus] = useState<LoginState>();
  const [starting, setStarting] = useState(false);
  const [requestFailed, setRequestFailed] = useState(false);
  const mounted = useRef(false);
  const revision = useRef(0);

  useEffect(() => {
    mounted.current = true;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const client = apiClient.captureConnection(() => active);
    const poll = async () => {
      const current = revision.current;
      try {
        const result = await client.get<LoginStatus>(endpoint);
        if (active && current === revision.current) setStatus(result.state);
      } catch (error: unknown) {
        if (active && current === revision.current) {
          setStatus((error as { status?: number }).status === 403 ? 'local_only' : 'unavailable');
        }
      } finally {
        if (active) timer = setTimeout(() => void poll(), 2000);
      }
    };
    void poll();
    return () => {
      active = false;
      mounted.current = false;
      clearTimeout(timer);
    };
  }, []);

  const canStart =
    status !== undefined &&
    [
      'idle',
      'closed',
      'failed',
      'ready',
      'needs_login',
      'proxy_failed',
      'session_unverified',
    ].includes(status);
  const start = async () => {
    if (starting || !canStart) return;
    revision.current++;
    setStarting(true);
    setRequestFailed(false);
    const client = apiClient.captureConnection(() => mounted.current);
    try {
      const result = await client.post<LoginStatus>(endpoint);
      if (mounted.current) setStatus(result.state);
    } catch {
      if (mounted.current) setRequestFailed(true);
    } finally {
      if (mounted.current) {
        revision.current++;
        setStarting(false);
      }
    }
  };

  return (
    <Modal open title={t('muse_video_login.title')} width={500} onClose={onClose}>
      <div className={styles.view}>
        <p className={styles.statusText} role="status" aria-live="polite">
          {t(`muse_video_login.${status ?? 'checking'}`)}
        </p>
        {requestFailed && <p role="alert">{t('muse_video_login.request_failed')}</p>}
        <Button type="button" disabled={!canStart} loading={starting} onClick={() => void start()}>
          {t('muse_video_login.open_browser')}
        </Button>
        {(status === 'unavailable' || status === 'unconfigured') && (
          <a href={setupGuide} target="_blank" rel="noopener noreferrer">
            {t('muse_video_login.setup')}
          </a>
        )}
      </div>
    </Modal>
  );
}
