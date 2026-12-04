export type AgentModel = {
  id: string;
  provider: string;
  type: string;
  tenant_generation_available: boolean;
  reference_upload_available: boolean;
};

type Job = {
  id: string;
  status: string;
  error?: string;
  output?: {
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

  return {
    async models(signal: AbortSignal): Promise<AgentModel[]> {
      const result = await (await request('/models?available=true', signal)).json();
      return result.data.filter((model: AgentModel) => model.tenant_generation_available);
    },
    async upload(file: File, signal: AbortSignal): Promise<string> {
      const body = new FormData();
      body.set('file', file);
      const result = await (await request('/media', signal, { method: 'POST', body })).json();
      return result.id;
    },
    async submit(model: string, kind: 'text' | 'video', body: unknown): Promise<string> {
      // Keep the submission response available after Stop so a queued job can be cancelled.
      const response = await request(
        `/models/${encodeURIComponent(model)}/${kind}/generate`,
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
      for (let attempt = 0; attempt < 600; attempt++) {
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
