import { describe, expect, test } from 'bun:test';
import { extractReviewedScript, parsePlan, runPlan, videoSteps } from '../src/features/agent/workflow';

describe('AI Agent workflow', () => {
  test('only offers written scripts for approval when the review contains the script marker', () => {
    expect(extractReviewedScript('The draft needs a stronger opening.')).toBeUndefined();
    expect(extractReviewedScript('Put <<<SCRIPT>>> before the rewrite.')).toBeUndefined();
    expect(extractReviewedScript('The draft is ready.\n<<<SCRIPT>>>\n ')).toBeUndefined();
    expect(extractReviewedScript('A short review.\r\n<<<SCRIPT>>>\r\nScene 1.\r\nScene 2.')).toBe(
      'Scene 1.\r\nScene 2.'
    );
  });

  test('rejects forward dependencies and unconfigured agents', () => {
    expect(() => parsePlan('[{"agent":"GPT","task":"Draft","after":[1]}]', ['GPT'])).toThrow();
    expect(() => parsePlan('[{"agent":"Claude","task":"Draft","after":[]}]', ['GPT'])).toThrow();
  });

  test('starts independent steps before releasing their dependent step', async () => {
    const plan = parsePlan(
      '[{"agent":"Gemini","task":"Analyze","after":[]},{"agent":"GPT","task":"Draft","after":[]},{"agent":"Claude","task":"Review","after":[1,2]}]',
      ['Gemini', 'GPT', 'Claude']
    );
    let finishAnalysis!: (value: string) => void;
    const analysis = new Promise<string>((resolve) => {
      finishAnalysis = resolve;
    });
    const started: string[] = [];
    const results = runPlan(
      plan,
      new AbortController().signal,
      async (step, inputs) => {
        started.push(step.agent);
        if (step.agent === 'Gemini') return analysis;
        return step.agent === 'GPT' ? 'draft' : inputs.join(' + ');
      },
      () => {
        throw new Error('Unexpected skip');
      }
    );

    await Promise.resolve();
    expect(started).toEqual(['Gemini', 'GPT']);
    finishAnalysis('analysis');
    expect(await results).toEqual(['analysis', 'draft', 'analysis + draft']);
  });

  test('skips dependent steps after Stop', async () => {
    const controller = new AbortController();
    const skipped: string[] = [];
    const started: string[] = [];
    await runPlan(
      videoSteps,
      controller.signal,
      async (step) => {
        started.push(step.agent);
        controller.abort();
        throw new Error('Stopped');
      },
      (step) => skipped.push(step.agent)
    );
    expect(started).toEqual(['Gemini']);
    expect(skipped).toEqual(['GPT', 'Claude']);
  });
});
