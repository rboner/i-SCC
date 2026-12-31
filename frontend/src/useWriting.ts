import { useEffect, useRef, useState } from 'react';

import { ApiError, type Campaign, type Channel, generate, type Text, type Written } from './api';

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

/**
 * Whether the campaign, as it is loaded now, says more about a text than the
 * call did: the audience is another one, the server is writing the text, there
 * is a newer one, or a call that lost its connection has become a text after all.
 */
function over({ written, error, before, audience }: Result, campaign: Campaign, last: Text | null): boolean {
  if (last?.status === 'generating') return true;
  // That a text came too late for a change is said after the change.
  const late = written?.outcome === 'ready' && !written.current;
  if (audience !== campaign.version) return !late;
  if (written && !late && (last?.version ?? 0) > written.version) return true;
  const lost = error !== undefined && !(error instanceof ApiError && error.code !== 'cut_off');
  return lost && (last?.version ?? 0) > before;
}

/**
 * The writing of the texts of a campaign: what has arrived of each, what its
 * last call ended with, and how to ask for another.
 */
export function useWriting(campaign: Campaign, channels: Channel[], onChange: () => Promise<void>) {
  const [drafts, setDrafts] = useState<Partial<Record<Channel, Draft>>>({});
  const [results, setResults] = useState<Partial<Record<Channel, Result>>>({});
  // The server writes on when the page is closed; only the listening stops.
  const stop = useRef(new AbortController());
  useEffect(() => {
    const listening = new AbortController();
    stop.current = listening;
    return () => listening.abort();
  }, []);

  const last = (channel: Channel) => campaign.texts[channel]?.last ?? null;
  // Written by another page, or by this one before it was loaded again.
  const elsewhere = channels.some((c) => !drafts[c] && last(c)?.status === 'generating');
  useEffect(() => {
    if (!elsewhere) return;
    let gone = false;
    let timer: ReturnType<typeof setTimeout>;
    // The next question waits for the answer: a new one takes the place of
    // one that is under way, and with a slow server none would ever come.
    const wait = () => {
      timer = setTimeout(() => {
        void onChange().then(() => {
          if (!gone) wait();
        });
      }, 2000);
    };
    wait();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [elsewhere, onChange]);
  const outdated = channels.filter((c) => {
    const result = results[c];
    return !drafts[c] && result && over(result, campaign, last(c));
  });
  if (outdated.length > 0) setResults((r) => ({ ...r, ...Object.fromEntries(outdated.map((c) => [c, undefined])) }));

  const write = async (channel: Channel) => {
    const signal = stop.current.signal;
    const about = { before: last(channel)?.version ?? 0, audience: campaign.version };
    setResults((r) => ({ ...r, [channel]: undefined }));
    setDrafts((d) => ({ ...d, [channel]: { subject: '', body: '', reasons: [] } }));
    let reasons: string[] = [];
    try {
      await generate(
        campaign.id,
        channel,
        (event) => {
          if (signal.aborted) return;
          if (event.kind === 'delta') {
            setDrafts((d) => {
              const draft = d[channel];
              return draft ? { ...d, [channel]: { ...draft, [event.field]: draft[event.field] + event.text } } : d;
            });
          } else if (event.kind === 'repair') {
            reasons = [...reasons, ...event.reasons];
            setDrafts((d) => ({ ...d, [channel]: { subject: '', body: '', reasons: event.reasons } }));
          } else {
            setResults((r) => ({ ...r, [channel]: { written: event.written, reasons, ...about } }));
          }
        },
        signal,
      );
    } catch (error) {
      if (!signal.aborted) setResults((r) => ({ ...r, [channel]: { error, ...about } }));
    }
    if (signal.aborted) return;
    // What arrived stays until the text of the server is here.
    await onChange();
    setDrafts((d) => ({ ...d, [channel]: undefined }));
  };

  const forget = (channel: Channel) => setResults((r) => ({ ...r, [channel]: undefined }));
  const busy = channels.some((c) => drafts[c] !== undefined) || elsewhere;
  return { drafts, results, write, forget, busy };
}
