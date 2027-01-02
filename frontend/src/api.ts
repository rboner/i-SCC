// The calls to the API.

import type {
  Campaign,
  CampaignEntry,
  Catalog,
  Changed,
  Channel,
  Mode,
  Offer,
  Progress,
  Reach,
  Reading,
  Review,
  Segment,
  WritingEvent,
  Written,
} from './types/api';

export const CHANNELS: Channel[] = ['sms', 'email'];

/** An answer of the API that is not a success. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    /** What went wrong, in one word; empty when the answer is not from the API. */
    readonly code: string,
    message: string,
    readonly problems: string[] = [],
    readonly changed?: Changed,
  ) {
    super(message);
  }
}

/**
 * Whether the campaign can be another one than the page shows after a call that
 * failed: it has been approved, or nobody knows what the server did with the call.
 */
export const mayHaveChanged = (error: unknown) =>
  !(error instanceof ApiError) || error.status >= 500 || error.code === 'approved';

async function failure(response: Response): Promise<ApiError> {
  let body: { error?: string; code?: string; problems?: string[]; changed?: Changed } = {};
  try {
    body = (await response.json()) as typeof body;
  } catch {
    // Not from the API: a proxy, or a server that is starting.
  }
  return new ApiError(
    response.status,
    body.code ?? '',
    body.error ?? `HTTP ${response.status}`,
    body.problems,
    body.changed,
  );
}

/**
 * How long a call may take, in milliseconds: one that reads, one that changes
 * something or works out a preview, and one that waits for the model. A server
 * that is there and never answers is away as well, and somebody has to hear it.
 */
const LIMIT = { read: 15_000, change: 60_000, model: 300_000 };

async function within<T>(limit: number, signal: AbortSignal | undefined, work: (signal: AbortSignal) => Promise<T>) {
  const late = new AbortController();
  const timer = setTimeout(() => late.abort(), limit);
  try {
    return await work(signal ? AbortSignal.any([signal, late.signal]) : late.signal);
  } finally {
    clearTimeout(timer);
  }
}

function call<T>(
  method: string,
  path: string,
  body?: unknown,
  signal?: AbortSignal,
  limit = method === 'GET' ? LIMIT.read : LIMIT.change,
): Promise<T> {
  return within(limit, signal, async (signal) => {
    const response = await fetch(`/api${path}`, {
      method,
      signal,
      ...(body === undefined ? {} : { body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' } }),
    });
    if (!response.ok) throw await failure(response);
    return (await response.json()) as T;
  });
}

export const api = {
  mode: (signal?: AbortSignal) => call<Mode>('GET', '/mode', undefined, signal),
  catalog: (signal?: AbortSignal) => call<Catalog>('GET', '/catalog', undefined, signal),
  list: (signal?: AbortSignal) => call<{ campaigns: CampaignEntry[] }>('GET', '/campaigns', undefined, signal),
  create: (brief: string) => call<{ id: number }>('POST', '/campaigns', { brief }),
  read: (id: number, signal?: AbortSignal) => call<Campaign>('GET', `/campaigns/${id}`, undefined, signal),
  setBrief: (id: number, brief: string) => call<unknown>('PUT', `/campaigns/${id}/brief`, { brief }),
  dropPhrase: (id: number, index: number, version: number) =>
    call<unknown>('POST', `/campaigns/${id}/phrases/${index}/drop`, { version }),
  setSegment: (id: number, segment: Segment, channels: Channel[], offer: Offer) =>
    call<{ version: number }>('PUT', `/campaigns/${id}/segment`, { ...segment, channels, offer }),
  reach: (id: number, signal?: AbortSignal) => call<Reach>('GET', `/campaigns/${id}/reach`, undefined, signal),
  setText: (id: number, channel: Channel, subject: string, body: string) =>
    call<{ version: number }>(
      'PUT',
      `/campaigns/${id}/content/${channel}`,
      channel === 'email' ? { subject, body } : { body },
    ),
  /** The word for everyone is given for one version of the audience, so that goes along. */
  review: (id: number, version: number, everyone: boolean) =>
    call<Review>('POST', `/campaigns/${id}/review`, { version, everyone }),
  /** A second answer to the same review is no mistake: the first one can have been lost. */
  approve: (id: number, review: number, accepted: boolean) =>
    call<unknown>('POST', `/campaigns/${id}/approve`, { review, accepted }),
  progress: (id: number, signal?: AbortSignal) => call<Progress>('GET', `/campaigns/${id}/progress`, undefined, signal),
};

/** The readings that are under way, each with the brief that is read. */
const reading = new Map<number, { brief: string; answer: Promise<Reading> }>();

/**
 * Has a brief read, which can take a minute. Whoever leaves the page and comes
 * back finds the reading that is under way, and does not ask for another one.
 */
export function readBrief(id: number, brief: string, fresh: boolean): Promise<Reading> {
  const answer = call<Reading>('POST', `/campaigns/${id}/audience`, { fresh }, undefined, LIMIT.model).finally(() => {
    if (reading.get(id)?.answer === answer) reading.delete(id);
  });
  reading.set(id, { brief, answer });
  return answer;
}

export const readingOf = (id: number) => reading.get(id);

/**
 * Splits what has arrived of a stream of server-sent events into the events
 * that are whole and the rest, which waits for more.
 */
export function splitEvents(arrived: string): { events: WritingEvent[]; rest: string } {
  const blocks = arrived.split('\n\n');
  const rest = blocks.pop() ?? '';
  const events: WritingEvent[] = [];
  for (const block of blocks) {
    let kind = '';
    let data = '';
    for (const line of block.split('\n')) {
      if (line.startsWith('event: ')) kind = line.slice(7);
      if (line.startsWith('data: ')) data += line.slice(6);
    }
    if (kind === 'delta') {
      const { field, text } = JSON.parse(data) as { field: 'subject' | 'body'; text: string };
      events.push({ kind, field, text });
    } else if (kind === 'repair') {
      events.push({ kind, reasons: (JSON.parse(data) as { reasons?: string[] }).reasons ?? [] });
    } else if (kind === 'final') {
      events.push({ kind, written: JSON.parse(data) as Written });
    }
  }
  return { events, rest };
}

/**
 * Has a text written, and hands over what there is to see on the way. It is a
 * POST, so the browser's EventSource cannot do it. The server writes the text
 * to its end also when this is stopped.
 */
export function generate(
  id: number,
  channel: Channel,
  show: (event: WritingEvent) => void,
  signal: AbortSignal,
): Promise<void> {
  return within(LIMIT.model, signal, async (signal) => {
    const response = await fetch(`/api/campaigns/${id}/content/${channel}/generate`, { method: 'POST', signal });
    if (!response.ok) throw await failure(response);
    if (!response.body) throw new ApiError(502, 'cut_off', 'the answer has no body');
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let waiting = '';
    let ended = false;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      const { events, rest } = splitEvents(waiting + value);
      waiting = rest;
      for (const event of events) {
        ended ||= event.kind === 'final';
        show(event);
      }
    }
    // A connection that is cut looks like an end, and the last event is missing.
    if (!ended) throw new ApiError(502, 'cut_off', 'the text did not arrive to its end');
  });
}
