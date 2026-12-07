import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import {
  isSourceBuildVersion,
  isSourceCommit,
  panelNeedsReload,
  sourceUpdateProgress,
  versionApi,
  type SourceUpdateStatus,
} from '@/services/api/version';

const repository = 'https://github.com/mktminhqpbga-glitch/AI-Gateway';
function localPanelURL(apiBase: string, commit: string): URL | undefined {
  const url = new URL(window.location.href);
  if (
    !apiBase ||
    new URL(apiBase, url).origin !== url.origin ||
    !url.pathname.endsWith('/management.html')
  )
    return;
  url.searchParams.set('agw-revision', commit);
  return url;
}

export function SourceUpdateActions({
  apiBase,
  appVersion,
  serverVersion,
}: {
  apiBase: string;
  appVersion: string;
  serverVersion?: string | null;
}) {
  const { t } = useTranslation();
  const [status, setStatus] = useState<SourceUpdateStatus>();
  const [pending, setPending] = useState<{ commit: string; requestedAt: number }>();
  const [error, setError] = useState(false);
  const [unmanaged, setUnmanaged] = useState(false);

  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    let settledCommit: string | undefined;
    const refresh = async () => {
      try {
        const next = await versionApi.sourceUpdate();
        if (!active) return;
        setUnmanaged(false);
        setStatus(next);
        setPending((request) => {
          if (
            !request ||
            next.current === request.commit ||
            next.state === 'failed' ||
            next.state === 'blocked'
          )
            return undefined;
          if (next.state === 'idle' && Date.now() - request.requestedAt > 15_000) return undefined;
          return request;
        });
        if (
          next.state === 'idle' &&
          settledCommit &&
          settledCommit !== next.current &&
          isSourceCommit(next.current)
        ) {
          const url = localPanelURL(apiBase, next.current);
          if (url) {
            window.location.replace(url.href);
            return;
          }
        }
        if (!settledCommit || next.state === 'idle') settledCommit = next.current;
        timer = setTimeout(() => void refresh(), 2500);
      } catch (failure) {
        if ((failure as { status?: number }).status === 404 && !settledCommit) {
          if (active) setUnmanaged(true);
          return;
        }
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
  const progress = sourceUpdateProgress(status?.state);
  const busy = !!pending || !!progress;
  const available =
    status?.state !== 'blocked' &&
    isSourceCommit(latest) &&
    isSourceCommit(current) &&
    latest !== current;
  const failed = error || status?.state === 'failed' || status?.state === 'blocked';
  const reason = status?.reason;
  const compareTarget = isSourceCommit(latest)
    ? latest
    : encodeURIComponent(status?.branch || 'main');
  const outdatedPanel = !busy && !!current && panelNeedsReload(appVersion, current);
  const reloadURL = outdatedPanel && current ? localPanelURL(apiBase, current) : undefined;

  const update = async () => {
    if (!available || !latest || busy) return;
    setError(false);
    setPending({ commit: latest, requestedAt: Date.now() });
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
      {unmanaged && isSourceBuildVersion(serverVersion) && (
        <a
          className="btn btn-ghost btn-sm"
          href={`${repository}/blob/work/README.md#bat-cap-nhat-tu-web`}
          target="_blank"
          rel="noopener noreferrer"
        >
          {t('system_info.source_update_setup_guide')}
        </a>
      )}
      {isSourceCommit(current) && (
        <a
          className="btn btn-ghost btn-sm"
          href={`${repository}/compare/${current}...${compareTarget}`}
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
      {reloadURL && (
        <Button
          type="button"
          size="sm"
          variant="secondary"
          onClick={() => window.location.replace(reloadURL.href)}
        >
          {t('system_info.source_update_reload_panel')}
        </Button>
      )}
      <div role="status">
        {busy && t(progress ?? 'system_info.source_update_queued')}
        {outdatedPanel && <div>{t('system_info.source_update_panel_outdated')}</div>}
        {!busy &&
          failed &&
          (reason
            ? t(`system_info.source_update_${reason}`, { branch })
            : t('system_info.source_update_failed'))}
      </div>
    </div>
  );
}
