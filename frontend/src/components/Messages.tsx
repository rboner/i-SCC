import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useCallback, useRef, useState } from 'react';

import { CHANNELS } from '../api';
import type { Campaign, Catalog, Channel } from '../types/api';
import { useWriting } from '../useWriting';
import { Message } from './Message';
import { RewriteDialog } from './RewriteDialog';

/**
 * The texts of a campaign, side by side. One button has every text written
 * that is missing, failed, or was written for another audience.
 */
export function Messages({
  campaign,
  channels,
  waits,
  typedIn,
  catalog,
  onTyped: tell,
  onChange,
}: {
  campaign: Campaign;
  channels: Channel[];
  /** A phrase of the brief waits for a decision, and a text for it. */
  waits: boolean;
  /** The channels whose text is typed and not saved. It stays also when its channel is taken out. */
  typedIn: Channel[];
  catalog: Catalog | undefined;
  /** Says whether something is typed into a text and not saved. */
  onTyped: (channel: Channel, is: boolean) => void;
  /** Loads the campaign again, and is over when it is here. */
  onChange: () => Promise<void>;
}) {
  const { drafts, results, write, forget, busy } = useWriting(campaign, channels, onChange);
  /** The channels to be written, and those of them whose text is from a person. */
  const [asking, setAsking] = useState<{ all: Channel[]; mine: Channel[] }>();
  // Where somebody has typed something and not saved it.
  const typed = useRef<Partial<Record<Channel, boolean>>>({});
  const onTyped = useCallback(
    (channel: Channel, is: boolean) => {
      typed.current[channel] = is;
      tell(channel, is);
    },
    [tell],
  );

  const shown = CHANNELS.filter((c) => channels.includes(c) || typedIn.includes(c));

  const current = (channel: Channel) => campaign.texts[channel]?.current ?? null;
  const last = (channel: Channel) => campaign.texts[channel]?.last ?? null;
  const needed = channels.filter((c) => {
    const text = current(c);
    return !text || text.stale;
  });

  const ask = (some: Channel[]) => {
    // What a person wrote is not written over without a word, saved or not.
    const mine = some.filter((c) => current(c)?.origin === 'human' || typed.current[c]);
    if (mine.length > 0) setAsking({ all: some, mine });
    else some.forEach((c) => void write(c));
  };
  const answer = (some: Channel[] = []) => {
    some.forEach((c) => void write(c));
    setAsking(undefined);
  };

  return (
    <>
      <Stack direction="row" sx={{ alignItems: 'center', gap: 2, mb: 2, flexWrap: 'wrap' }}>
        <Typography variant="h2">Mesajlar</Typography>
        {needed.length > 0 && (
          <Button variant="contained" disabled={busy || waits} onClick={() => ask(needed)}>
            {needed.some((c) => current(c) ?? last(c)) ? 'Eksik ve eski metinleri yazdır' : 'Metinleri yazdır'}
          </Button>
        )}
        {needed.length > 0 && waits && (
          <Typography color="textSecondary">Önce karar bekleyen ifadeye karar verin.</Typography>
        )}
      </Stack>
      <Box sx={{ display: 'grid', gap: 3, gridTemplateColumns: { xs: '1fr', md: `repeat(${shown.length}, 1fr)` } }}>
        {shown.map((channel) => (
          <Message
            key={channel}
            campaign={campaign.id}
            channel={channel}
            current={current(channel)}
            last={last(channel)}
            draft={drafts[channel]}
            result={results[channel]}
            waits={waits}
            gone={channels.includes(channel) ? undefined : channels.length > 0 ? 'channel' : 'audience'}
            catalog={catalog}
            onTyped={onTyped}
            onRewrite={() => ask([channel])}
            onChange={() => {
              forget(channel);
              return onChange();
            }}
          />
        ))}
      </Box>
      <RewriteDialog
        channels={asking?.mine}
        onClose={() => answer()}
        onKeep={() => answer(asking?.all.filter((c) => !asking.mine.includes(c)))}
        onRewrite={() => answer(asking?.all)}
      />
    </>
  );
}
