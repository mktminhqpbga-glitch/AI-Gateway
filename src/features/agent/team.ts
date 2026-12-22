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

// Submit in order, then follow only the receipts in this wave. If submission is
// interrupted, earlier receipts remain in the warehouse and are never resent.
export async function runStudioBatch(
  rows: string[],
  parallel: boolean,
  signal: AbortSignal,
  submit: (row: string, index: number) => Promise<string>,
  follow: (id: string) => Promise<void>,
  cancel: (id: string) => Promise<void>
) {
  const width = parallel ? 3 : 1;
  const pending = new Set<string>();
  try {
    for (let first = 0; first < rows.length; first += width) {
      for (let i = first; i < Math.min(first + width, rows.length); i++) {
        signal.throwIfAborted();
        pending.add(await submit(rows[i], i));
      }
      signal.throwIfAborted();
      const done = await Promise.allSettled(
        Array.from(pending, async (id) => {
          await follow(id);
          pending.delete(id);
        })
      );
      const failed = done.find((item) => item.status === 'rejected');
      if (failed) throw failed.reason;
    }
  } finally {
    if (signal.aborted) await Promise.allSettled(Array.from(pending, (id) => cancel(id)));
  }
}
