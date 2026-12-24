type TelemetryLevel = 'info' | 'warn' | 'error';

export function reportClientError(
  event: string,
  err: unknown,
  level: TelemetryLevel = 'error'
): void {
  if (typeof window === 'undefined') return;
  const message =
    err instanceof Error ? err.message : typeof err === 'string' ? err : String(err);
  const stack = err instanceof Error ? err.stack : undefined;

  const body = JSON.stringify({
    level,
    event,
    message,
    stack,
    url: window.location.href
  });

  try {
    if (navigator.sendBeacon) {
      const blob = new Blob([body], { type: 'application/json' });
      if (navigator.sendBeacon('/api/telemetry', blob)) {
        return;
      }
    }
    // Fire-and-forget: the response (including 429) is intentionally ignored and never auto-retried.
    void fetch('/api/telemetry', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body,
      keepalive: true
    }).catch(() => {});
  } catch {
    // Telemetry must never break the UI.
  }
}

export function installGlobalErrorHandlers(): () => void {
  if (typeof window === 'undefined') return () => {};

  const onError = (ev: ErrorEvent) => {
    reportClientError('client.uncaught_error', ev.error ?? ev.message, 'error');
  };
  const onRejection = (ev: PromiseRejectionEvent) => {
    reportClientError('client.unhandled_rejection', ev.reason, 'error');
  };

  window.addEventListener('error', onError);
  window.addEventListener('unhandledrejection', onRejection);
  return () => {
    window.removeEventListener('error', onError);
    window.removeEventListener('unhandledrejection', onRejection);
  };
}
