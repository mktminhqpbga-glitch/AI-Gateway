import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Modal } from '@/components/ui/Modal';
import { apiClient } from '@/services/api';
import { CopyButton } from './CopyButton';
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
  | 'desktop_required'
  | 'unconfigured'
  | 'unavailable'
  | 'worker_starting'
  | 'worker_start_failed'
  | 'local_only';
type LoginStatus = {
  state: LoginState;
  desktop_available?: boolean;
  can_start_worker?: boolean;
  setup_config_path?: string;
};

export function MuseVideoLoginDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const [status, setStatus] = useState<LoginStatus>();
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
        if (active && current === revision.current) setStatus(result);
      } catch (error: unknown) {
        if (active && current === revision.current) {
          const state =
            (error as { status?: number }).status === 403 ? 'local_only' : 'unavailable';
          setStatus({ state });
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

  const state = status?.state;
  const needsSetup =
    state === 'unconfigured' || state === 'unavailable' || state === 'worker_start_failed';
  const manualSetup = needsSetup && !status?.can_start_worker;
  const needsDesktop = state === 'desktop_required' || status?.desktop_available === false;
  const configPath = manualSetup ? status?.setup_config_path : undefined;
  const setupCommand = configPath
    ? `python3 plugins/muse-video/start.py '${configPath.replace(/'/g, "'\\''")}'`
    : null;
  const canStart =
    state !== undefined &&
    !needsDesktop &&
    (status?.can_start_worker ||
      [
        'idle',
        'closed',
        'failed',
        'ready',
        'needs_login',
        'proxy_failed',
        'session_unverified',
      ].includes(state));
  const start = async () => {
    if (starting || !canStart) return;
    revision.current++;
    setStarting(true);
    setRequestFailed(false);
    const client = apiClient.captureConnection(() => mounted.current);
    try {
      const result = await client.post<LoginStatus>(endpoint);
      if (mounted.current) setStatus(result);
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
      <div className={`${styles.view} ${styles.stack}`}>
        <p className={styles.statusText} role="status" aria-live="polite">
          {t(
            `muse_video_login.${status?.can_start_worker && state !== 'worker_start_failed' ? 'worker_available' : (state ?? 'checking')}`
          )}
        </p>
        {needsDesktop && state !== 'desktop_required' && (
          <p className={styles.hint}>{t('muse_video_login.desktop_required')}</p>
        )}
        {setupCommand && (
          <div>
            <p className={styles.hint}>{t('muse_video_login.setup_command')}</p>
            <div className={styles.codeRow}>
              <code className={styles.code}>{setupCommand}</code>
              <CopyButton value={setupCommand} label={t('muse_video_login.copy_command')} />
            </div>
          </div>
        )}
        {requestFailed && <p role="alert">{t('muse_video_login.request_failed')}</p>}
        {manualSetup || needsDesktop ? (
          <a
            className="btn btn-primary"
            href={setupGuide}
            target="_blank"
            rel="noopener noreferrer"
          >
            {t('muse_video_login.setup')}
          </a>
        ) : (
          <Button
            type="button"
            disabled={!canStart}
            loading={starting || state === 'worker_starting'}
            onClick={() => void start()}
          >
            {t('muse_video_login.open_browser')}
          </Button>
        )}
      </div>
    </Modal>
  );
}
