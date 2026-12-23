import { useRef, useState, useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import type { createAgentClient } from './agentApi';
import { widget } from './projects';
type Client = ReturnType<typeof createAgentClient>;
export function Preview({ client, id }: { client: Client; id: string }) {
  const [asset, setAsset] = useState<{ url: string; type: string }>();
  const [failed, setFailed] = useState(false);
  const { t } = useTranslation();
  const active = useRef<AbortController | null>(null);
  useEffect(
    () => () => {
      active.current?.abort();
      if (asset) URL.revokeObjectURL(asset.url);
    },
    [asset]
  );
  async function show() {
    active.current?.abort();
    const ctrl = new AbortController();
    active.current = ctrl;
    try {
      const blob = await client.media(id, ctrl.signal);
      if (!ctrl.signal.aborted) setAsset({ url: URL.createObjectURL(blob), type: blob.type });
    } catch {
      if (!ctrl.signal.aborted) setFailed(true);
    }
  }
  if (!asset)
    return (
      <Button onClick={show}>{failed ? t('agent.checkJob') : t('agent.studio.preview')}</Button>
    );
  return (
    <>
      {asset.type.startsWith('audio/') ? (
        <audio controls src={asset.url} />
      ) : asset.type.startsWith('video/') ? (
        <video controls src={asset.url} />
      ) : (
        <img alt={id} src={asset.url} />
      )}
      <a download={id + '.' + asset.type.split('/')[1]} href={asset.url}>
        {t('agent.studio.download')}
      </a>
    </>
  );
}

export function Output({ text, choose }: { text: string; choose?: (data: string) => void }) {
  const data = widget(text);
  if (data?.type === 'table')
    return (
      <table>
        <thead>
          <tr>
            {data.headers.map((h, i) => (
              <th key={i}>{h}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {data.rows.map((r, i) => (
            <tr key={i}>
              {r.map((v, j) => (
                <td key={j}>{v}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    );
  if (data?.type === 'options' && choose)
    return (
      <>
        {data.options.map((v, i) => (
          <Button variant="secondary" key={i} onClick={() => choose(v)}>
            {v}
          </Button>
        ))}
      </>
    );
  if (data?.type === 'progress')
    return (
      <label>
        {data.label} · {data.value}% <progress max={100} value={data.value} />
      </label>
    );
  return <p style={{ whiteSpace: 'pre-wrap' }}>{text}</p>;
}
