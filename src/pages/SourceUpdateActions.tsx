import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { versionApi, type SourceUpdateStatus } from '@/services/api/version';

const repository = 'https://github.com/mktminhqpbga-glitch/AI-Gateway';
const isCommit = (value?: string) => /^[a-f0-9]{40}$/.test(value ?? '');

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
          if (next.current === commit || next.state === 'failed' || next.state === 'blocked') return undefined;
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
  const busy = !!pending || status?.state === 'building' || status?.state === 'restarting';
  const available = status?.state !== 'blocked' && isCommit(latest) && isCommit(current) && latest !== current;
  const failed = error || status?.state === 'failed' || status?.state === 'blocked';
  const reason = status?.reason;
  const compareTarget = isCommit(latest) ? latest : encodeURIComponent(status?.branch || 'main');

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
      {isCommit(current) && (
        <a className="btn btn-ghost btn-sm" href={`${repository}/compare/${current}...${compareTarget}`} target="_blank" rel="noopener noreferrer">
          {t('system_info.source_compare')}
        </a>
      )}
      {status && (
        <Button type="button" size="sm" variant="secondary" disabled={!available} loading={busy} onClick={() => void update()}>
          {t('system_info.source_update_restart')}
        </Button>
      )}
      <div role="status">
        {busy && t('system_info.source_updating')}
        {!busy && failed && (
          reason ? t(`system_info.source_update_${reason}`, { branch: status?.branch }) :
            t('system_info.source_update_failed')
        )}
      </div>
    </div>
  );
}
