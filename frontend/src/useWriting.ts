import { useEffect, useRef, useState } from 'react';

import { ApiError, generate } from './api';
import type { Campaign, Channel, Text } from './types/api';
import type { Draft, Result } from './types/page';

/**
 * Whether the campaign, as it is loaded now, says more about a text than the
 * call did: the audience is another one, the server is writing the text, or
 * there is a newer text than the one the call ended with. A call that ended
 * without one gives way to a good text. Where a connection was lost any newer
 * text is what became of it; the reason of another error says more than that.
 */
function over({ written, error, before, audience }: Result, campaign: Campaign, channel: Channel): boolean {
  if (campaign.texts[channel]?.last?.status === 'generating') return true;
  // That a text came too late for a change is said after the change.
  const late = written?.outcome === 'ready' && !written.current;
  if (audience !== campaign.version) return !late;
  const newest = newestOf(campaign, channel);
  if (!newest || late) return false;
  if (written) return newest.version > written.version;
  const lost = !(error instanceof ApiError && error.code !== 'cut_off');
  return newest.version > before && (lost || newest.status === 'ready');
}

/** The newest text of a channel. The API names it as the last one only when it is not the current one. */
function newestOf(campaign: Campaign, channel: Channel): Text | null {
  const texts = campaign.texts[channel];
  return texts?.last ?? texts?.current ?? null;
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
    return !drafts[c] && result && over(result, campaign, c);
  });
  if (outdated.length > 0) setResults((r) => ({ ...r, ...Object.fromEntries(outdated.map((c) => [c, undefined])) }));

  const write = async (channel: Channel) => {
    const signal = stop.current.signal;
    const about = { before: newestOf(campaign, channel)?.version ?? 0, audience: campaign.version };
    setResults((r) => ({ ...r, [channel]: undefined }));
    setDrafts((d) => ({ ...d, [channel]: { subject: '', body: '', reasons: [] } }));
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
            setDrafts((d) => ({ ...d, [channel]: { subject: '', body: '', reasons: event.reasons } }));
          } else {
            setResults((r) => ({ ...r, [channel]: { written: event.written, ...about } }));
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
