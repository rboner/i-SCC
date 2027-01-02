import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogContentText from '@mui/material/DialogContentText';
import DialogTitle from '@mui/material/DialogTitle';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useCallback, useRef, useState } from 'react';

import type { Campaign, Catalog, Channel } from '../types/api';
import { useWriting } from '../useWriting';
import { CHANNEL } from '../words';
import { Message } from './Message';

/**
 * The texts of a campaign, side by side. One button has every text written
 * that is missing, failed, or was written for another audience.
 */
export function Messages({
  campaign,
  channels,
  waits,
  catalog,
  onTyped: tell,
  onChange,
}: {
  campaign: Campaign;
  channels: Channel[];
  /** A phrase of the brief waits for a decision, and a text for it. */
  waits: boolean;
  catalog: Catalog | undefined;
  /** Says whether something is typed into a text and not saved. */
  onTyped: (channel: Channel, is: boolean) => void;
  /** Loads the campaign again, and is over when it is here. */
  onChange: () => Promise<void>;
}) {
  const { drafts, results, write, forget, busy } = useWriting(campaign, channels, onChange);
  const [asking, setAsking] = useState<Channel[]>();
  // Where somebody has typed something and not saved it.
  const typed = useRef<Partial<Record<Channel, boolean>>>({});
  const onTyped = useCallback(
    (channel: Channel, is: boolean) => {
      typed.current[channel] = is;
      tell(channel, is);
    },
    [tell],
  );

  const current = (channel: Channel) => campaign.texts[channel]?.current ?? null;
  const last = (channel: Channel) => campaign.texts[channel]?.last ?? null;
  const needed = channels.filter((c) => {
    const text = current(c);
    return !text || text.stale;
  });

  const ask = (some: Channel[]) => {
    // What a person wrote is not written over without a word, saved or not.
    if (some.some((c) => current(c)?.origin === 'human' || typed.current[c])) setAsking(some);
    else some.forEach((c) => void write(c));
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
      <Box sx={{ display: 'grid', gap: 3, gridTemplateColumns: { xs: '1fr', md: `repeat(${channels.length}, 1fr)` } }}>
        {channels.map((channel) => (
          <Message
            key={channel}
            campaign={campaign.id}
            channel={channel}
            current={current(channel)}
            last={last(channel)}
            draft={drafts[channel]}
            result={results[channel]}
            waits={waits}
            catalog={catalog}
            onTyped={onTyped}
            onRewrite={() => ask([channel])}
            onSaved={() => {
              forget(channel);
              return onChange();
            }}
          />
        ))}
      </Box>
      <Dialog open={asking !== undefined} onClose={() => setAsking(undefined)}>
        <DialogTitle>Kendi yazdığınız metnin yerine yenisi yazılsın mı?</DialogTitle>
        <DialogContent>
          <DialogContentText>{asking?.map((c) => CHANNEL[c]).join(' ve ')} metni baştan yazılacak.</DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setAsking(undefined)}>Benimki kalsın</Button>
          <Button
            variant="contained"
            onClick={() => {
              asking?.forEach((c) => void write(c));
              setAsking(undefined);
            }}
          >
            Yenisini yazdır
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}
