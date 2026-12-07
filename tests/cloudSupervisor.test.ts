import { expect, test } from 'bun:test';
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const supervisor = fileURLToPath(new URL('../scripts/cloud-supervise.sh', import.meta.url));

test('updates from a Git archive using the Go toolchain installed for Cloud', async () => {
  const fixture = mkdtempSync(join(tmpdir(), 'ai-gateway-supervisor-'));
  const repo = join(fixture, 'repo');
  const tools = join(fixture, 'tools');
  const runtime = join(fixture, 'runtime');
  const update = join(runtime, 'update');
  const previousStage = join(runtime, 'candidate.previous');
  const fallback = join(fixture, 'fallback');
  const write = (path: string, data: string) => writeFileSync(path, data, { mode: 0o600 });
  const executable = (path: string, script: string) =>
    writeFileSync(path, `#!/usr/bin/env bash\nset -euo pipefail\n${script}\n`, { mode: 0o700 });
  const git = (...args: string[]) => {
    const result = Bun.spawnSync(['git', '-C', repo, ...args]);
    if (result.exitCode !== 0) throw new Error(result.stderr.toString());
    return result.stdout.toString().trim();
  };

  let supervisorProcess: ReturnType<typeof Bun.spawn> | undefined;
  try {
    for (const dir of [
      join(repo, 'backend'),
      join(repo, 'dist'),
      join(runtime, 'update'),
      join(previousStage, 'dist'),
      fallback,
      join(tools, 'bin'),
      join(tools, 'go1.26.10', 'bin'),
    ])
      mkdirSync(dir, { recursive: true });

    git('init', '-b', 'main');
    git('config', 'user.name', 'Test');
    git('config', 'user.email', 'test@example.invalid');
    git('config', `url.${repo}.insteadOf`, 'https://github.com/mktminhqpbga-glitch/AI-Gateway.git');
    write(join(repo, 'backend', 'go.mod'), 'module example.invalid/test\n\ngo 1.26.10\n');
    git('add', 'backend/go.mod');
    git('commit', '-m', 'Initial release');
    git('commit', '--allow-empty', '-m', 'New release');
    const target = git('rev-parse', 'HEAD');
    const previousCommit = git('rev-parse', 'HEAD^');
    git('checkout', '--detach', 'HEAD^');
    write(join(runtime, 'config.yaml'), '');
    executable(join(previousStage, 'cli-proxy-api'), 'exec sleep 30');
    write(join(previousStage, 'dist', 'index.html'), 'previous panel');
    write(join(update, 'active'), `${previousCommit} candidate.previous\n`);

    executable(join(tools, 'bin', 'cli-proxy-api'), 'exec sleep 30');
    executable(
      join(tools, 'bin', 'bun'),
      `
if [[ "$*" == 'run build' ]]; then
  mkdir dist
  printf '%s' "$VERSION" > dist/index.html
fi`
    );
    executable(
      join(tools, 'bin', 'curl'),
      `
if [[ "\${*: -1}" == */management.html ]]; then
  cat "$MANAGEMENT_STATIC_PATH"
fi`
    );
    executable(join(fallback, 'go'), 'echo "Wrong go executable" >&2; exit 1');
    executable(
      join(tools, 'go1.26.10', 'bin', 'go'),
      `
if [[ "$*" == 'env GOVERSION' ]]; then
  echo go1.26.10
  exit 0
fi
[[ "$1" == build ]]
if [[ " $* " != *' -buildvcs=false '* ]]; then
  echo 'Archive build attempted to stamp VCS metadata' >&2
  exit 1
fi
while [[ "$1" != -o ]]; do shift; done
cp "$FIXTURE_TOOLS/bin/cli-proxy-api" "$2"`
    );

    supervisorProcess = Bun.spawn(
      ['bash', supervisor, repo, tools, runtime, join(runtime, 'config.yaml')],
      {
        env: {
          ...Bun.env,
          PATH: `${fallback}:${Bun.env.PATH}`,
          AI_GATEWAY_UPDATE_PORT: '18317',
          FIXTURE_RUNTIME: runtime,
          FIXTURE_TOOLS: tools,
        },
        stdout: 'ignore',
        stderr: 'ignore',
      }
    );
    const waitFor = async (
      predicate: (status: { current: string; latest: string; state: string }) => boolean
    ) => {
      const deadline = Date.now() + 5000;
      const statusPath = join(update, 'status.json');
      while (Date.now() < deadline) {
        // The supervisor atomically replaces this file. Read through one file
        // descriptor so the size and contents come from the same revision.
        if (existsSync(statusPath)) {
          const status = JSON.parse(readFileSync(statusPath, 'utf8'));
          if (predicate(status)) return status;
        }
        if (supervisorProcess?.exitCode != null) {
          throw new Error(`Supervisor exited (${supervisorProcess.exitCode})`);
        }
        await Bun.sleep(50);
      }
      throw new Error('Timed out waiting for the supervisor');
    };

    await waitFor(({ latest }) => latest === target);
    write(join(update, 'request'), `${target}\n`);
    const status = await waitFor(({ current, state }) => current === target || state === 'failed');
    if (status.state === 'failed') throw new Error(readFileSync(join(update, 'build.log'), 'utf8'));
    expect(status.state).toBe('idle');
    const active = readFileSync(join(update, 'active'), 'utf8').trim().split(/\s+/);
    expect(active[0]).toBe(target);
    expect(readFileSync(join(runtime, active[1]!, 'dist', 'management.html'), 'utf8')).toBe(target);
  } finally {
    supervisorProcess?.kill();
    await supervisorProcess?.exited;
    rmSync(fixture, { recursive: true, force: true });
  }
}, 45_000);
