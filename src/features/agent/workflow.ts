export const WORKERS = ['Gemini', 'GPT', 'Claude'] as const;
export type Worker = (typeof WORKERS)[number];

export type Step = {
  id: string;
  agent: Worker;
  task: string;
  after: string[];
};

export const videoSteps: Step[] = [
  {
    id: 'analysis',
    agent: 'Gemini',
    after: [],
    task: 'Analyze the sample video scene by scene. Describe editing pace, visuals and dialogue. Distinguish observations from assumptions.',
  },
  {
    id: 'script',
    agent: 'GPT',
    after: ['analysis'],
    task: 'Write a new advertising script using the video analysis and the brief. Include scene timings, visuals and dialogue.',
  },
  {
    id: 'review',
    agent: 'Claude',
    after: ['script'],
    task: 'Critique the draft briefly. Then write the exact marker <<<SCRIPT>>> on a line by itself, followed by a complete revised script suitable for video generation.',
  },
];

export function parsePlan(content: string, allowed: readonly Worker[]): Step[] {
  const parsed: unknown = JSON.parse(content.trim().replace(/^```(?:json)?\s*|\s*```$/g, ''));
  if (!Array.isArray(parsed) || !parsed.length || parsed.length > 6) {
    throw new Error('A plan must contain between 1 and 6 steps.');
  }
  const steps = parsed.map((value: unknown, index): Step => {
    if (!value || typeof value !== 'object') throw new Error('Invalid step.');
    const { agent, task, after } = value as Record<string, unknown>;
    if (
      !allowed.includes(agent as Worker) ||
      typeof task !== 'string' ||
      !task.trim() ||
      task.length > 2000 ||
      !Array.isArray(after) ||
      after.some(
        (dependency: unknown) =>
          typeof dependency !== 'number' ||
          !Number.isInteger(dependency) ||
          dependency < 1 ||
          dependency > index
      )
    ) {
      throw new Error('A step must use a configured agent and depend only on earlier steps.');
    }
    return {
      id: String(index + 1),
      agent: agent as Worker,
      task: task.trim(),
      after: [...new Set(after.map(String))],
    };
  });
  return steps;
}

export function extractReviewedScript(review: string): string | undefined {
  const marker = /^[ \t]*<<<SCRIPT>>>[ \t]*\r?$/m.exec(review);
  if (!marker) return undefined;
  return review.slice(marker.index + marker[0].length).trim() || undefined;
}

export async function runPlan(
  steps: Step[],
  signal: AbortSignal,
  execute: (step: Step, inputs: string[]) => Promise<string>,
  skip: (step: Step) => void
) {
  const jobs = new Map<string, Promise<string | undefined>>();
  for (const step of steps) {
    const job = (async () => {
      const inputs = await Promise.all(step.after.map((id) => jobs.get(id)));
      if (signal.aborted || inputs.some((input) => input === undefined)) {
        skip(step);
        return;
      }
      try {
        return await execute(step, inputs as string[]);
      } catch {
        return undefined;
      }
    })();
    jobs.set(step.id, job);
  }
  return Promise.all(jobs.values());
}
