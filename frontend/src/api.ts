// What the API says, and the calls to it. The names are those of the JSON.

export type Channel = 'sms' | 'email';
export const CHANNELS: Channel[] = ['sms', 'email'];

export interface Condition {
  id: string;
  type: 'attribute' | 'number' | 'event' | 'cart_abandoned';
  field?: string;
  event?: string;
  category?: string;
  operator?: string;
  values?: string[];
  value?: number;
  within_days?: number;
  /** Nobody named the window; it goes when another one is chosen. */
  window_assumed?: boolean;
  min_count?: number;
}

export interface Segment {
  scope: 'filtered' | 'everyone';
  rule?: { match: 'all' | 'any'; conditions: Condition[] } | null;
}

export type Role = 'audience' | 'offer' | 'tone' | 'channel' | 'other';

export interface Phrase {
  source_phrase: string;
  role: Role;
  note: string;
  condition_ids: string[] | null;
  verdict: 'mapped' | 'unsupported' | 'unclear' | '';
  resolution?: string;
  /** The phrase waits for a decision, and the campaign with it. */
  open: boolean;
}

export interface Warning {
  kind: string;
  condition_id?: string;
  value?: string;
  text: string;
}

export interface Offer {
  discount: string;
  code: string;
  ends: string;
}

export interface Audience {
  rule: string;
  /** Each condition in words, by its id. */
  conditions: Record<string, string>;
  segment: Segment;
  channels: Channel[];
  criteria: Phrase[];
  offer: Offer;
  warnings: Warning[];
}

export interface Problem {
  code: string;
  text: string;
  example?: string;
}

export interface Text {
  channel: Channel;
  version: number;
  status: 'generating' | 'ready' | 'failed';
  origin: 'model' | 'human';
  subject: string;
  body: string;
  stale: boolean;
  problems: Problem[];
  warnings: { code: string; value: string; text: string }[];
  parts?: number;
}

export interface Campaign {
  id: number;
  brief: string;
  status: 'draft' | 'sending' | 'completed';
  rule: string;
  rule_problem?: string;
  version?: number;
  audience?: Audience;
  texts: Partial<Record<Channel, { current: Text | null; last: Text | null }>>;
}

export interface CampaignEntry {
  id: number;
  brief: string;
  status: Campaign['status'];
  created_at: string;
  planned: number;
}

export interface Reading extends Audience {
  outcome: 'ready' | 'needs_decision' | 'no_audience' | 'refused' | 'unusable' | 'failed';
  current: boolean;
  refused?: string;
  problems?: string[];
  /** Why there was no whole answer: `cut_off` when it was longer than its limit. */
  cause?: string;
}

export interface Counts {
  matched: number;
  no_address: number;
  no_consent: number;
  duplicate: number;
  sending: number;
}

export interface Reach {
  matched: number;
  /** How many customers there are. */
  customers: number;
  /** These are all customers or nearly, whatever the rule looks like. */
  everyone: boolean;
  channels: Partial<Record<Channel, Counts>>;
  conditions: Record<string, { people: number; note?: string }>;
}

export interface Sample {
  name: string;
  subject: string;
  body: string;
  letters: number;
  parts?: number;
}

export interface Review {
  id: number;
  as_of: string;
  expires_at: string;
  audience: Audience;
  /** `most_parts` is the most that an SMS to anybody here is charged as. */
  channels: Partial<
    Record<Channel, { counts: Counts; typical: Sample | null; longest: Sample | null; most_parts?: number }>
  >;
  to_accept: { kind: string; channel?: Channel; value?: string; text: string }[];
}

export interface Changed {
  /** Messages, by who gets them: somebody with two channels can be there twice. */
  left: { customer: number; name: string; channel: Channel }[];
  left_count: number;
  joined: { customer: number; name: string; channel: Channel }[];
  joined_count: number;
  /** People, and not messages. */
  texts: number;
  edited: boolean;
  /** The audience has become every customer or nearly, or is not any more: `everyone_now` says which. */
  everyone: boolean;
  everyone_now: boolean;
}

export type State = 'queued' | 'sending' | 'retry_wait' | 'sent' | 'failed' | 'dead' | 'skipped';

export interface ChannelProgress {
  planned: number;
  states: Partial<Record<State, number>>;
  per_second: number;
  paused_until?: string;
  failing: number;
  maybe_delivered: number;
  oldest_due_seconds: number;
}

export interface Progress {
  id: number;
  status: Campaign['status'];
  at: string;
  /** Both channels. One that the campaign does not go out by has no messages planned. */
  channels: Partial<Record<Channel, ChannelProgress>>;
}

export interface Catalog {
  values: Record<string, string[]>;
  /** The most characters a brief may have. */
  brief: number;
  /** The highest numbers a rule may have. */
  most: { age: number; within_days: number; min_count: number };
  text: { sms: number; subject: number; first_name: string; neutral: string; opt_out: string; store: string };
}

export interface Mode {
  llm_mode: 'mock' | 'real';
  key_set: boolean;
}

export interface Written {
  version: number;
  outcome: 'ready' | 'faulty' | 'refused' | 'failed';
  current: boolean;
  subject: string;
  body: string;
  problems: Problem[];
  refused?: string;
  reason?: string;
}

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

async function call<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const response = await fetch(`/api${path}`, {
    method,
    signal,
    ...(body === undefined ? {} : { body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' } }),
  });
  if (!response.ok) throw await failure(response);
  return (await response.json()) as T;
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
    call<unknown>('PUT', `/campaigns/${id}/segment`, { ...segment, channels, offer }),
  reach: (id: number, signal?: AbortSignal) => call<Reach>('GET', `/campaigns/${id}/reach`, undefined, signal),
  setText: (id: number, channel: Channel, subject: string, body: string) =>
    call<unknown>('PUT', `/campaigns/${id}/content/${channel}`, channel === 'email' ? { subject, body } : { body }),
  /** The word for everyone is given for one version of the audience, so that goes along. */
  review: (id: number, version: number, everyone: boolean) =>
    call<Review>('POST', `/campaigns/${id}/review`, { version, everyone }),
  approve: (id: number, review: number, accepted: boolean) =>
    call<unknown>('POST', `/campaigns/${id}/approve`, { review, accepted }),
  progress: (id: number, signal?: AbortSignal) => call<Progress>('GET', `/campaigns/${id}/progress`, undefined, signal),
};

const reading = new Map<number, Promise<Reading>>();

/**
 * Has a brief read, which can take a minute. Whoever leaves the page and comes
 * back finds the reading that is under way, and does not ask for another one.
 */
export function readBrief(id: number, fresh: boolean): Promise<Reading> {
  const answer = call<Reading>('POST', `/campaigns/${id}/audience`, { fresh }).finally(() => {
    if (reading.get(id) === answer) reading.delete(id);
  });
  reading.set(id, answer);
  return answer;
}

export const readingOf = (id: number): Promise<Reading> | undefined => reading.get(id);

export type WritingEvent =
  | { kind: 'delta'; field: 'subject' | 'body'; text: string }
  | { kind: 'repair'; reasons: string[] }
  | { kind: 'final'; written: Written };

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
export async function generate(
  id: number,
  channel: Channel,
  show: (event: WritingEvent) => void,
  signal: AbortSignal,
): Promise<void> {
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
}
