import {
  parseRetryAfterSeconds,
  tooManyRequestsMessage,
  temporarilyUnavailableMessage
} from './rateLimit.ts';

export interface SSEEvent {
  event: string;
  data: string;
}

/**
 * Incrementally parses Server-Sent Events frames from a text buffer.
 * Returns the remaining incomplete trailing fragment to carry into the next chunk.
 */
export function parseSSEBuffer(buffer: string, onEvent: (ev: SSEEvent) => void): string {
  const normalized = buffer.replace(/\r\n/g, '\n');
  const frames = normalized.split('\n\n');
  const remainder = frames.pop() ?? '';

  for (const frame of frames) {
    if (!frame.trim()) continue;
    let eventName = 'message';
    const dataLines: string[] = [];

    for (const line of frame.split('\n')) {
      if (line.startsWith(':')) continue;
      if (line.startsWith('event:')) {
        eventName = line.slice(6).trim() || 'message';
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trimStart());
      }
    }

    if (dataLines.length > 0) {
      onEvent({ event: eventName, data: dataLines.join('\n') });
    }
  }

  return remainder;
}

export interface StreamFlightSearchCallbacks {
  onStage?: (stage: { stage: string; message: string }) => void;
  onIntent?: (intent: any) => void;
  onResults?: (partial: any) => void;
  onExplanation?: (exp: {
    summary: string;
    reasoning: string;
    suggestedFollowUps: string[];
    degraded?: boolean;
  }) => void;
  onDone?: (fullResponse: any) => void;
}

/**
 * Executes POST /api/llm/flights/search using fetch() + ReadableStream with SSE framing.
 * Using fetch() instead of browser EventSource preserves POST JSON bodies, real HTTP error
 * status codes (422/429/502/503) before streaming, and avoids unintended auto-reconnect retries.
 */
export async function streamFlightSearch(
  payload: Record<string, unknown>,
  callbacks: StreamFlightSearchCallbacks,
  signal?: AbortSignal
): Promise<any> {
  const res = await fetch('/api/llm/flights/search', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'text/event-stream, application/json'
    },
    credentials: 'same-origin',
    body: JSON.stringify(payload),
    signal
  });

  if (!res.ok) {
    const errData = await res.json().catch(() => ({}));
    if (res.status === 422) {
      throw new Error(errData.clarificationQuestion || errData.error || 'Please clarify your flight search details.');
    }
    if (res.status === 429) {
      throw new Error(tooManyRequestsMessage(parseRetryAfterSeconds(res, errData)));
    }
    if (res.status === 503) {
      throw new Error(temporarilyUnavailableMessage(parseRetryAfterSeconds(res, errData)));
    }
    throw new Error(errData.error || `HTTP error ${res.status}`);
  }

  const contentType = res.headers.get('content-type') || '';
  if (!contentType.includes('text/event-stream') || !res.body) {
    const data = await res.json();
    callbacks.onDone?.(data);
    return data;
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  let finalResponse: any = null;

  const dispatch = (ev: SSEEvent) => {
    let parsed: any;
    try {
      parsed = JSON.parse(ev.data);
    } catch {
      return;
    }
    switch (ev.event) {
      case 'stage':
        callbacks.onStage?.(parsed);
        break;
      case 'intent':
        callbacks.onIntent?.(parsed);
        break;
      case 'results':
        callbacks.onResults?.(parsed);
        break;
      case 'explanation':
        callbacks.onExplanation?.(parsed);
        break;
      case 'done':
        finalResponse = parsed;
        callbacks.onDone?.(parsed);
        break;
    }
  };

  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    buffer = parseSSEBuffer(buffer, dispatch);
  }
  if (buffer.trim()) {
    parseSSEBuffer(buffer + '\n\n', dispatch);
  }

  return finalResponse;
}
