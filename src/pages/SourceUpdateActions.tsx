import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { isSourceCommit, versionApi, type SourceUpdateStatus } from '@/services/api/version';

const repository = 'https://github.com/mktminhqpbga-glitch/AI-Gateway';

export function SourceUpdateActions({ apiBase }: { apiBase: string }) {
  const { t } = useTranslation();
  const [status, setStatus] = useState<SourceUpdateStatus>();
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState(false);

  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try {
        const next = await versionApi.sourceUpdate();
        if (!active) return;
        setStatus(next);
        setPending((commit) => {
          if (next.current === commit || next.state === 'failed' || next.state === 'blocked')
            return undefined;
          return commit;
        });
        timer = setTimeout(() => void refresh(), 2500);
      } catch (failure) {
        if ((failure as { status?: number }).status === 404) return;
        if (active) timer = setTimeout(() => void refresh(), 5000);
      }
    };
    void refresh();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [apiBase]);

  const latest = status?.latest;
  const current = status?.current;
  const branch = status?.branch || t('system_info.version_unknown');
  const compareTarget = isSourceCommit(latest) ? latest : status?.branch;
  const busy =
    !!pending ||
    status?.state === 'queued' ||
    status?.state === 'building' ||
    status?.state === 'restarting';
  const available =
    status?.state !== 'blocked' &&
    isSourceCommit(latest) &&
    isSourceCommit(current) &&
    latest !== current;
  const failureMessage = status?.reason
    ? `system_info.source_update_${status.reason}`
    : 'system_info.source_update_failed';

  const update = async () => {
    if (!available || !latest || busy) return;
    setError(false);
    setPending(latest);
    try {
      await versionApi.requestSourceUpdate(latest);
    } catch {
      setPending(undefined);
      setError(true);
    }
  };

  return (
    <div>
      {status && <div>{t('system_info.source_update_branch', { branch })}</div>}
      {isSourceCommit(current) && compareTarget && (
        <a
          className="btn btn-ghost btn-sm"
          href={`${repository}/compare/${current}...${encodeURIComponent(compareTarget)}`}
          target="_blank"
          rel="noopener noreferrer"
        >
          {t('system_info.source_compare')}
        </a>
      )}
      {status && (
        <Button
          type="button"
          size="sm"
          variant="secondary"
          disabled={!available}
          loading={busy}
          onClick={() => void update()}
        >
          {t('system_info.source_update_restart')}
        </Button>
      )}
      <div role="status">
        {busy && t('system_info.source_updating')}
        {!busy &&
          (error || status?.state === 'failed' || status?.state === 'blocked') &&
          t(failureMessage, { branch })}
      </div>
    </div>
  );
}
