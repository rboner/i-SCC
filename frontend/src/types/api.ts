// What the API says. The names are those of the JSON.

export type Channel = 'sms' | 'email';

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
  /** The brief that was read. */
  brief: string;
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
  /** The version of the audience that was counted. */
  version: number;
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

export type WritingEvent =
  | { kind: 'delta'; field: 'subject' | 'body'; text: string }
  | { kind: 'repair'; reasons: string[] }
  | { kind: 'final'; written: Written };
