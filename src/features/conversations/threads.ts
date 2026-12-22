import type { AgentModel, Job } from '../agent/agentApi';
import type { Member } from '../agent/team';
export type Room = {
  id: string;
  title: string;
  project: string;
  pinned: boolean;
  trash: boolean;
  updated: string;
  account: string;
  version: number;
};
export type Account = {
  id: string;
  daily_limit: number;
  limit: number;
  used: number;
  proxy_enabled: boolean;
  running?: boolean;
  paused: boolean;
};
export type Directory = { data: Room[]; accounts: Account[] };
export type Turn = Job & {
  prompt: string;
  employee: string;
  type: string;
  archive_expired?: boolean;
  references?: string[];
  source?: string;
};
export type Transcript = { room: Room; turns: Turn[] };
export type Asset = { media_id: string; mime: string };
export const modes = ['text', 'image', 'video', 'edit', 'extend'] as const;
export type Mode = (typeof modes)[number];
export function modeFor(m: AgentModel): Mode | undefined {
  if (m.type === 'text') return 'text';
  if (m.provider !== 'muse-http') return;
  switch (m.muse_operation) {
    case 'muse-http-image':
      return 'image';
    case 'muse-http-video':
      return 'video';
    case 'muse-http-video-edit':
      return 'edit';
    case 'muse-http-video-extend':
      return 'extend';
  }
}
export function roomsFor(data: Room[], search: string, trash: boolean) {
  const term = search.trim().toLowerCase();
  return data
    .filter((r) => r.trash === trash && (r.title + ' ' + r.project).toLowerCase().includes(term))
    .sort(
      (a, b) =>
        Number(b.pinned) - Number(a.pinned) ||
        a.project.localeCompare(b.project) ||
        b.updated.localeCompare(a.updated)
    );
}
export function mentions(prompt: string, team: Member[]) {
  const ids = [
    ...new Set([...prompt.matchAll(/(?:^|\s)@([a-z][a-z0-9-]{1,63})(?![\w-])/g)].map((m) => m[1])),
  ];
  if (ids.length > 6 || ids.some((id) => !team.some((m) => m.id === id))) throw Error();
  return ids;
}
export const pending = (job?: Job) =>
  !!job && ['queued', 'dispatching', 'running', 'resuming'].includes(job.status);
export function answer(job: Job) {
  const value = job.output?.choices?.[0]?.message?.content;
  return typeof value === 'string' ? value : '';
}
export const contextOf = (turns: Turn[]) =>
  turns
    .filter((t) => t.status === 'completed' && answer(t))
    .slice(-6)
    .map((t) => t.prompt + '\n' + (t.employee || t.model) + ' · ' + answer(t))
    .join('\n')
    .slice(-3000);
export function validFiles(mode: Mode, files: File[], assets: Asset[]) {
  const images = /\.(png|jpe?g|webp)$/i;
  const docs = /\.(pdf|md|json|csv|txt)$/i;
  const video = mode === 'edit' || mode === 'extend';
  const refs = files.filter((f) => !f.name.toLowerCase().endsWith('.mp4'));
  const sources = files.filter((f) => !refs.includes(f));
  return (
    sources.length + assets.filter((a) => a.mime === 'video/mp4').length === Number(video) &&
    sources.every((f) => f.size > 0 && f.size <= 20000000) &&
    refs.length + assets.filter((a) => a.mime !== 'video/mp4').length <= 7 &&
    refs.every(
      (f) =>
        f.size > 0 &&
        f.size <= 2097152 &&
        (images.test(f.name) || (mode === 'text' && docs.test(f.name)))
    ) &&
    refs.reduce((s, f) => s + f.size, 0) <= 2800000 &&
    assets.every((a) => a.mime === 'video/mp4' || a.mime.startsWith('image/'))
  );
}
