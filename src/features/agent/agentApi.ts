import { readFrames, type Frame, type Project, type Tool, type ToolResult } from './projects';
import type { Team } from './team';
export type AgentModel = {
  id: string;
  provider: string;
  muse_operation?: string;
  type: string;
  tenant_generation_available: boolean;
  reference_upload_available: boolean;
};

export type Job = {
  charged_credits?: number;
  reserved_credits?: number;
  created_at?: string;
  employee_id?: string;
  project?: string;
  model?: string;
  id: string;
  status: string;
  error?: string;
  output?: {
    data?: { media_id?: string }[];
    choices?: { message?: { content?: string } }[];
    media_id?: string;
    url?: string;
  };
};

const activeStates = new Set(['queued', 'running', 'dispatching', 'resuming']);

export function createAgentClient(origin: string, key: string) {
  async function request(path: string, signal?: AbortSignal, options: RequestInit = {}) {
    const headers = new Headers(options.headers);
    headers.set('Authorization', `Bearer ${key}`);
    const response = await fetch(`${origin}/v1/tenant${path}`, {
      ...options,
      signal,
      headers,
      cache: 'no-store',
      redirect: 'error',
    });
    if (!response.ok) throw new Error(`Gateway HTTP ${response.status}`);
    return response;
  }

  const jobPath = (id: string) => `/jobs/${encodeURIComponent(id)}`;

  const send = (path: string, signal: AbortSignal, body: unknown, method = 'POST') =>
    request(path, signal, {
      method,
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  const projectPath = (id: string) => '/projects/' + encodeURIComponent(id);
  return {
    async projects(
      signal: AbortSignal
    ): Promise<Pick<Project, 'id' | 'name' | 'version' | 'next'>[]> {
      return (await (await request('/projects', signal)).json()).data;
    },
    async project(id: string, signal: AbortSignal): Promise<Project> {
      return (await request(projectPath(id), signal)).json();
    },
    async saveProject(project: Project, signal: AbortSignal): Promise<Project> {
      const { id, version, name, knowledge, nodes, next, every_minutes } = project;
      return (
        await send(
          projectPath(id),
          signal,
          { id, version, name, knowledge, nodes, next, every_minutes },
          'PUT'
        )
      ).json();
    },
    async continueDiscussion(
      p: Project,
      members: string[],
      message: string,
      signal: AbortSignal
    ): Promise<Project> {
      return (
        await send(projectPath(p.id) + '/continue', signal, {
          version: p.version,
          members,
          message,
        })
      ).json();
    },
    async command(
      p: Project,
      action: 'start' | 'stop' | 'delete',
      signal: AbortSignal
    ): Promise<Project> {
      return (await send(projectPath(p.id) + '/' + action, signal, { version: p.version })).json();
    },
    async events(id: string, signal: AbortSignal, receive: (data: Frame) => void) {
      const response = await request(projectPath(id) + '/events', signal);
      if (!response.body || !response.headers.get('content-type')?.includes('text/event-stream'))
        throw Error('SSE');
      await readFrames(response.body, receive);
    },
    async servers(signal: AbortSignal): Promise<string[]> {
      return (await (await request('/mcp', signal)).json()).data;
    },
    async tools(server: string, signal: AbortSignal): Promise<Tool[]> {
      return (await (await send('/mcp/' + encodeURIComponent(server), signal, {})).json()).data;
    },
    async callTool(
      server: string,
      tool: string,
      args: unknown,
      signal: AbortSignal
    ): Promise<ToolResult> {
      return (
        await (
          await send('/mcp/' + encodeURIComponent(server), signal, {
            tool,
            arguments: args,
            approved: true,
          })
        ).json()
      ).data;
    },
    async getTeam(signal: AbortSignal): Promise<Team> {
      return (await request('/team', signal)).json();
    },
    async saveTeam(team: Team, signal: AbortSignal): Promise<{ version: number }> {
      return (
        await request('/team', signal, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(team),
        })
      ).json();
    },
    async jobs(signal: AbortSignal): Promise<Job[]> {
      return (await (await request('/jobs', signal)).json()).data;
    },
    async getJob(id: string, signal: AbortSignal): Promise<Job> {
      return (await request(jobPath(id), signal)).json();
    },
    async media(id: string, signal: AbortSignal) {
      return (await request('/media/' + encodeURIComponent(id), signal)).blob();
    },
    async models(signal: AbortSignal): Promise<AgentModel[]> {
      const result = await (await request('/models?available=true', signal)).json();
      return result.data.filter((model: AgentModel) => model.tenant_generation_available);
    },
    async upload(file: File, signal: AbortSignal, source = false): Promise<string> {
      const body = new FormData();
      body.set('file', file);
      const result = await (
        await request(source ? '/media?purpose=video-source' : '/media', signal, {
          method: 'POST',
          body,
        })
      ).json();
      return result.id;
    },
    async submit(
      model: string,
      kind: 'text' | 'image' | 'video',
      body: unknown,
      employee = '',
      edit = false
    ): Promise<string> {
      // Keep the submission response available after Stop so a queued job can be cancelled.
      const response = await request(
        `/models/${encodeURIComponent(model)}/${kind}/${edit ? 'edit' : 'generate'}${employee ? '?employee=' + encodeURIComponent(employee) : ''}`,
        AbortSignal.timeout(30_000),
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'Idempotency-Key': crypto.randomUUID() },
          body: JSON.stringify(body),
        }
      );
      const result = await response.json();
      return result.job_id;
    },
    async wait(id: string, signal: AbortSignal, update: (status: string) => void): Promise<Job> {
      for (let attempt = 0; attempt < 960; attempt++) {
        const job: Job = await (await request(jobPath(id), signal)).json();
        update(job.status);
        if (!activeStates.has(job.status)) return job;
        await new Promise<void>((resolve) => setTimeout(resolve, 2000));
        signal.throwIfAborted();
      }
      throw new Error('Job is still pending. Check the task warehouse before resubmitting.');
    },
    async cancel(id: string) {
      await request(`${jobPath(id)}/cancel`, AbortSignal.timeout(10_000), { method: 'POST' });
    },
    async download(id: string) {
      const body = await (
        await request(`/media/${encodeURIComponent(id)}`, AbortSignal.timeout(120_000))
      ).blob();
      const url = URL.createObjectURL(body);
      const link = document.createElement('a');
      link.href = url;
      link.download = `${id}.mp4`;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 30_000);
    },
  };
}

export function readVideo(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(reader.error);
    reader.onload = () => resolve(String(reader.result));
    reader.readAsDataURL(file);
  });
}
