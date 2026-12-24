import { useId, useRef, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Modal } from '@/components/ui/Modal';
import { GatewayError, type AgentModel, type createAgentClient } from '../agent/agentApi';
import type { Member, Team } from '../agent/team';
import { prepareEmployee, suggestHandle } from './employees';
import styles from './ConversationsPage.module.scss';

type Props = {
  team: Team;
  member?: Member;
  project: string;
  preferredModel?: string;
  models: AgentModel[];
  client: ReturnType<typeof createAgentClient>;
  onClose: () => void;
  onSaved: (team: Team, id: string) => void;
  onConflict: () => void;
};

export function EmployeeDialog({
  team,
  member,
  project,
  preferredModel,
  models,
  client,
  onClose,
  onSaved,
  onConflict,
}: Props) {
  const { t } = useTranslation();
  const formId = useId();
  const chat = models.filter((m) => m.type === 'text' && m.tenant_generation_available);
  const preferred = chat.find((m) => m.id === preferredModel) ?? chat[0];
  const [draft, setDraft] = useState<Member>(
    () =>
      member ?? {
        id: '',
        identity: '',
        model: preferred?.id ?? '',
        project,
        skills: '',
        soul: '',
        memory: '',
        budget: 0,
      }
  );
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const [handleEdited, setHandleEdited] = useState(!!member);
  const handle = handleEdited ? draft.id : suggestHandle(draft.identity);
  const blocked = !chat.length
    ? 'threads.noChatModel'
    : !member && team.members.length >= 50
      ? 'threads.teamFull'
      : '';
  function change(patch: Partial<Member>) {
    setDraft((old) => ({ ...old, ...patch }));
    if (error !== 'threads.teamConflict') setError('');
  }
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (pending.current || blocked || error === 'threads.teamConflict') return;
    const next = prepareEmployee(team, { ...draft, id: handle }, models, member?.id);
    if (!next.team) {
      setError(next.error);
      return;
    }
    pending.current = true;
    setBusy(true);
    try {
      const { version } = await client.saveTeam(next.team, AbortSignal.timeout(30000));
      onSaved({ ...next.team, version }, next.member.id);
    } catch (err) {
      if (err instanceof GatewayError && err.status === 409) {
        setError('threads.teamConflict');
        onConflict();
      } else {
        setError('threads.saveFailed');
      }
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <Modal
      open
      width={600}
      title={member ? t('threads.editMember', { id: member.id }) : t('threads.addMember')}
      onClose={onClose}
      closeDisabled={busy}
      footer={
        <div className={styles.employeeFooter}>
          {(blocked || error) && <p role="alert">{t(blocked || error)}</p>}
          <div className={styles.employeeActions}>
            <Button type="button" variant="secondary" disabled={busy} onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              form={formId}
              loading={busy}
              disabled={!!blocked || error === 'threads.teamConflict'}
            >
              {t('agent.studio.save')}
            </Button>
          </div>
        </div>
      }
    >
      <form id={formId} onSubmit={save} className={styles.employeeForm}>
        <fieldset disabled={busy}>
          <label>
            {t('agent.studio.identity')}
            <input
              required
              className="input"
              maxLength={200}
              value={draft.identity}
              onChange={(e) => change({ identity: e.target.value })}
            />
          </label>
          <label>
            {t('threads.handle')}
            <input
              className="input"
              value={handle}
              readOnly={!!member}
              autoCapitalize="none"
              autoComplete="off"
              maxLength={65}
              onChange={(e) => {
                setHandleEdited(true);
                change({ id: e.target.value.replace(/^@/, '').toLowerCase() });
              }}
            />
          </label>
          <label className={styles.wide}>
            {t('agent.chooseModel')}
            <select
              className="input"
              required
              value={chat.some((m) => m.id === draft.model) ? draft.model : ''}
              onChange={(e) => change({ model: e.target.value })}
            >
              <option value="" disabled>
                {t('agent.chooseModel')}
              </option>
              {chat.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.provider} · {m.label || m.id}
                </option>
              ))}
            </select>
          </label>
          <label>
            {t('agent.studio.project')}
            <input
              className="input"
              value={draft.project}
              maxLength={200}
              onChange={(e) => change({ project: e.target.value })}
            />
          </label>
          <label>
            {t('agent.studio.budget')}
            <input
              className="input"
              type="number"
              step={1}
              min={0}
              max={1e12}
              required
              value={Number.isNaN(draft.budget) ? '' : draft.budget}
              onChange={(e) => change({ budget: e.target.valueAsNumber })}
            />
          </label>
          {(['soul', 'skills', 'memory'] as const).map((field) => (
            <label className={styles.wide} key={field}>
              {t('agent.studio.' + field)}
              <textarea
                className="input"
                rows={2}
                value={draft[field]}
                onChange={(e) => change({ [field]: e.target.value })}
              />
            </label>
          ))}
        </fieldset>
        <small>{t('threads.teamScope')}</small>
      </form>
    </Modal>
  );
}
