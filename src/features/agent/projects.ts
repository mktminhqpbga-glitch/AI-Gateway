import type { Job } from './agentApi';
export type FlowNode = {
  id: string;
  employee: string;
  task: string;
  after: string[];
  x: number;
  y: number;
  source?: string;
  references?: string[];
};
export type Run = {
  id: string;
  state: string;
  started: string;
  jobs: Record<string, string>;
  problem?: string;
};
export type Project = {
  id: string;
  version: number;
  name: string;
  knowledge: string;
  nodes: FlowNode[];
  next: string;
  every_minutes: number;
  team_version?: number;
  run?: Run;
  history?: Run[];
};
export type Frame = { version: number; next: string; run?: Run; jobs: Record<string, Job> };
export type Tool = { name: string; description: string; schema: unknown };
export type ToolResult = { failed: boolean; text: string; structured?: unknown };

export function newNode(employee: string, task: string, index: number): FlowNode {
  return {
    id: 'step-' + crypto.randomUUID(),
    employee,
    task,
    after: [],
    x: 20 + (index % 3) * 318,
    y: 20 + Math.floor(index / 3) * 300,
  };
}
export function newProject(): Project {
  return {
    id: 'project-' + crypto.randomUUID(),
    name: '',
    knowledge: '',
    version: 0,
    nodes: [],
    next: '',
    every_minutes: 0,
  };
}
export function parseDirector(text: string, allowed: string[]): FlowNode[] {
  const data: unknown = JSON.parse(text.trim().replace(/^```(?:json)?\s*|\s*```$/g, ''));
  if (!Array.isArray(data) || !data.length || data.length > 16) throw Error();
  const nodes: FlowNode[] = [];
  for (const step of data) {
    if (
      !step ||
      !allowed.includes(step.employee) ||
      typeof step.task !== 'string' ||
      !step.task.trim() ||
      step.task.length > 3000 ||
      !Array.isArray(step.after) ||
      step.after.length > 16 ||
      step.after.some(
        (n: unknown) => typeof n !== 'number' || !Number.isInteger(n) || n < 1 || n > nodes.length
      )
    )
      throw Error();
    const node = newNode(step.employee, step.task.trim(), nodes.length);
    node.after = Array.from(new Set<string>(step.after.map((n: number) => nodes[n - 1].id)));
    nodes.push(node);
  }
  return nodes;
}

export function dependsOn(
  nodes: FlowNode[],
  start: string,
  target: string,
  visited = new Set<string>()
): boolean {
  if (start === target) return true;
  if (visited.has(start)) return false;
  visited.add(start);
  return (
    nodes.find((n) => n.id === start)?.after.some((id) => dependsOn(nodes, id, target, visited)) ??
    false
  );
}

type Widget =
  | { type: 'table'; headers: string[]; rows: string[][] }
  | { type: 'options'; options: string[] }
  | { type: 'progress'; label: string; value: number };
const shortList = (a: unknown): a is string[] =>
  Array.isArray(a) &&
  a.length > 0 &&
  a.length <= 12 &&
  a.every((v) => typeof v === 'string' && v.length <= 500);
export function widget(text: string): Widget | undefined {
  if (text.length > 64000) return;
  try {
    const data = JSON.parse(text.trim().replace(/^```(?:json)?\s*|\s*```$/g, ''));
    if (
      data.type === 'table' &&
      shortList(data.headers) &&
      Array.isArray(data.rows) &&
      data.rows.length <= 40 &&
      data.rows.every((r: unknown) => shortList(r) && r.length === data.headers.length)
    )
      return { type: 'table', headers: data.headers, rows: data.rows };
    if (data.type === 'options' && shortList(data.options))
      return { type: 'options', options: data.options };
    if (
      data.type === 'progress' &&
      Number.isFinite(data.value) &&
      data.value >= 0 &&
      data.value <= 100 &&
      typeof data.label === 'string'
    )
      return { type: 'progress', label: data.label, value: data.value };
  } catch {
    return;
  }
}

export async function readFrames(
  body: ReadableStream<Uint8Array>,
  onFrame: (frame: Frame) => void
) {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      if (buffer.length > 2000000) throw Error('SSE');
      const parts = buffer.split(/\r?\n\r?\n/);
      buffer = parts.pop() ?? '';
      for (const event of parts) {
        const data = event
          .split(/\r?\n/)
          .filter((l) => l.startsWith('data:'))
          .map((l) => l.slice(5).trimStart())
          .join('\n');
        if (data) onFrame(JSON.parse(data));
      }
    }
  } finally {
    reader.releaseLock();
  }
}
