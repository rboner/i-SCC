// What the page makes of it for itself.

import type { Channel, Offer, Phrase, Segment, Written } from './api';

export interface Loaded<T> {
  value: T | undefined;
  error: unknown;
  /** Asks again. It is over when the answer is there, or the error. */
  reload: () => Promise<void>;
}

/** What a text is made of while it is written. */
export interface Draft {
  subject: string;
  body: string;
  /** Why the text is written again. */
  reasons: string[];
}

/** What the last call for a text ended with. */
export interface Result {
  written?: Written;
  /** Why it was written again, once for each time; empty when it was not. */
  reasons?: string[];
  error?: unknown;
  /** The newest version there was before it. */
  before: number;
  /** The version of the audience it was made for. */
  audience: number | undefined;
}

export interface Edit {
  segment: Segment;
  channels: Channel[];
  offer: Offer;
}

export interface Piece {
  text: string;
  phrase?: Phrase;
}

/** What was said about one version of an audience before its approval. */
export interface Said {
  version: number;
  everyone?: boolean;
  asked?: boolean;
  error?: unknown;
  /** The error is about the version before this one, and goes with the next. */
  carried?: boolean;
}

/** What somebody edits: the version they began with, and what they have saved over it. */
export interface Edited<T> {
  version: number;
  value: T;
  /** There until the campaign is loaded with it. */
  saved?: {
    as: number;
    /** Something was changed after that, and was not saved with it. */
    changed: boolean;
  };
}
