const KNOWN_STATES = new Set([
  'checking',
  'idle',
  'queued',
  'opening',
  'open',
  'closed',
  'failed',
  'verifying',
  'ready',
  'needs_login',
  'proxy_failed',
  'session_unverified',
  'desktop_required',
  'unconfigured',
  'worker_starting',
  'worker_start_failed',
  'unavailable',
]);

export const museSessionTranslationKey = (state: string) =>
  `muse_video_login.${KNOWN_STATES.has(state) ? state : 'unavailable'}`;
