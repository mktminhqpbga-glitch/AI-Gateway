import type { AgentModel } from '../agent/agentApi';
import type { Member, Team } from '../agent/team';

export function suggestHandle(identity: string) {
  return identity
    .toLowerCase()
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .replace(/đ/g, 'd')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^[^a-z]+/, '')
    .slice(0, 64)
    .replace(/-+$/, '');
}

export function prepareEmployee(team: Team, draft: Member, models: AgentModel[], editing?: string) {
  const id = draft.id.trim().replace(/^@/, '').toLowerCase();
  if (!/^[a-z][a-z0-9-]{1,63}$/.test(id)) return { error: 'threads.handleHint' } as const;
  const existing = team.members.some((m) => m.id === id);
  if (!editing && existing) return { error: 'threads.duplicate' } as const;
  if (!editing && team.members.length >= 50) return { error: 'threads.teamFull' } as const;
  if (editing && (!existing || editing !== id)) return { error: 'threads.teamConflict' } as const;
  if (
    !models.some((m) => m.id === draft.model && m.type === 'text' && m.tenant_generation_available)
  )
    return { error: 'threads.noChatModel' } as const;
  const member = { ...draft, id, identity: draft.identity.trim(), project: draft.project.trim() };
  const size = (text: string) => new TextEncoder().encode(text).length;
  if (
    !member.identity ||
    size(member.identity) > 200 ||
    size(member.project) > 200 ||
    size(member.soul) + size(member.skills) + size(member.memory) > 8000 ||
    !Number.isSafeInteger(member.budget) ||
    member.budget < 0 ||
    member.budget > 1e12
  )
    return { error: 'threads.profileLimits' } as const;
  const members = editing
    ? team.members.map((m) => (m.id === id ? member : m))
    : [...team.members, member];
  return { team: { ...team, members }, member } as const;
}
