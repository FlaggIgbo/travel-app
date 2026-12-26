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
