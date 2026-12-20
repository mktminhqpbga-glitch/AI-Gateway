export type Member = {
  id: string;
  identity: string;
  project: string;
  model: string;
  memory: string;
  skills: string;
  soul: string;
  budget: number;
};
export type Team = { version: number; knowledge: string; members: Member[] };

export function parseBackup(data: string, version: number): Team {
  const raw = JSON.parse(data);
  if (
    raw?.format !== 'gateway-team-v1' ||
    typeof raw.knowledge !== 'string' ||
    !Array.isArray(raw.members) ||
    raw.members.length > 50
  )
    throw Error();
  const ids = new Set<string>();
  const members = raw.members.map((m: Member) => {
    if (
      !m ||
      ![m.identity, m.project, m.model, m.memory, m.skills, m.soul, m.id].every(
        (v) => typeof v === 'string'
      ) ||
      !/^[a-z][a-z0-9-]{1,63}$/.test(m.id) ||
      ids.has(m.id) ||
      !Number.isSafeInteger(m.budget) ||
      m.budget < 0 ||
      !m.identity.trim()
    )
      throw Error();
    ids.add(m.id);
    const { id, identity, project, model, memory, skills, soul, budget } = m;
    return { id, identity, project, model, memory, skills, soul, budget };
  });
  return { version, knowledge: raw.knowledge, members };
}

export const tasksFor = (input: string, batch: boolean) =>
  (batch ? input.split(/\r?\n/) : [input]).map((s) => s.trim()).filter(Boolean);
