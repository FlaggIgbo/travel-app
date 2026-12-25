export function parseRetryAfterSeconds(res: Response, body?: unknown): number {
  let raw: unknown;
  if (body && typeof body === 'object' && 'retryAfter' in body) {
    raw = (body as { retryAfter?: unknown }).retryAfter;
  }
  if (raw === undefined || raw === null || raw === '') {
    raw = res.headers.get('Retry-After');
  }
  const parsed = typeof raw === 'number' ? raw : Number.parseInt(String(raw ?? ''), 10);
  if (!Number.isFinite(parsed) || parsed < 1) return 1;
  return Math.ceil(parsed);
}

export function tooManyRequestsMessage(retryAfterSeconds: number): string {
  const seconds = Number.isFinite(retryAfterSeconds) && retryAfterSeconds >= 1
    ? Math.ceil(retryAfterSeconds)
    : 1;
  return `Too many requests. Try again in ${seconds} seconds`;
}

export function temporarilyUnavailableMessage(retryAfterSeconds: number): string {
  const seconds = Number.isFinite(retryAfterSeconds) && retryAfterSeconds >= 1
    ? Math.ceil(retryAfterSeconds)
    : 5;
  return `Search is temporarily unavailable. Try again in ${seconds} seconds`;
}
