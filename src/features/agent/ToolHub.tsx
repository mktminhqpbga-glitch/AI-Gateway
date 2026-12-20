import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import type { createAgentClient } from './agentApi';
import type { Tool, ToolResult } from './projects';
import { Output } from './Output';
import styles from './Studio.module.scss';

export function ToolHub({
  client,
  active,
  onAdd,
}: {
  client: ReturnType<typeof createAgentClient>;
  active: boolean;
  onAdd: (text: string) => void;
}) {
  const { t } = useTranslation();
  const [servers, setServers] = useState<string[]>([]);
  const [server, setServer] = useState('');
  const [tools, setTools] = useState<Tool[]>([]);
  const [name, setName] = useState('');
  const [input, setInput] = useState('{}');
  const [error, setError] = useState('');
  const [result, setResult] = useState<ToolResult>();
  const [busy, setBusy] = useState(false);
  const running = useRef<AbortController | null>(null);
  useEffect(() => () => running.current?.abort(), []);
  async function run(fn: (s: AbortSignal) => Promise<void>) {
    if (running.current) return;
    const ctrl = new AbortController();
    running.current = ctrl;
    setBusy(true);
    setError('');
    setResult(undefined);
    try {
      await fn(ctrl.signal);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
      running.current = null;
    }
  }
  const tool = tools.find((item) => item.name === name);
  const text = result?.text || JSON.stringify(result?.structured, null, 2) || '';
  if (!active) return null;
  return (
    <section>
      <p>{t('agent.desk.mcpNote')}</p>
      <fieldset disabled={busy} style={{ border: 0, minWidth: 0, padding: 0 }}>
        <div className={styles.actions}>
          <Button
            onClick={() =>
              run(async (signal) => {
                const all = await client.servers(signal);
                setServers(all);
                setServer('');
                setTools([]);
                if (!all.length) setError(t('agent.desk.noMcp'));
              })
            }
          >
            {t('agent.studio.refresh')}
          </Button>
          {servers.map((id) => (
            <Button
              key={id}
              variant={id === server ? 'primary' : 'secondary'}
              onClick={() =>
                run(async (signal) => {
                  setName('');
                  setServer(id);
                  setTools([]);
                  setTools(await client.tools(id, signal));
                })
              }
            >
              {id}
            </Button>
          ))}
        </div>
        {server && (
          <label>
            {t('agent.desk.tool')}
            <select
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setInput('{}');
                setResult(undefined);
              }}
            >
              <option value="">—</option>
              {tools.map((x) => (
                <option key={x.name}>{x.name}</option>
              ))}
            </select>
          </label>
        )}
        {tool && (
          <>
            <p>{tool.description}</p>
            <details>
              <summary>JSON Schema</summary>
              <pre>{JSON.stringify(tool.schema, null, 2)}</pre>
            </details>
            <label>
              JSON
              <textarea rows={4} value={input} onChange={(e) => setInput(e.target.value)} />
            </label>
            <Button
              onClick={() =>
                run(async (signal) => {
                  const args = JSON.parse(input);
                  if (!args || typeof args !== 'object' || Array.isArray(args))
                    throw Error(t('agent.studio.invalid'));
                  if (
                    window.confirm(
                      t('agent.desk.confirm') + '\n' + server + ' / ' + tool.name + '\n' + input
                    )
                  )
                    setResult(await client.callTool(server, name, args, signal));
                })
              }
            >
              {t('agent.desk.invoke')}
            </Button>
          </>
        )}
        {result && (
          <>
            <strong>{t(result.failed ? 'agent.status.failed' : 'agent.status.completed')}</strong>
            <Output text={text} />
            {text && !result.failed && (
              <Button onClick={() => onAdd(text)}>{t('agent.desk.addKnowledge')}</Button>
            )}
          </>
        )}
      </fieldset>
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
