import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useId, useRef, useState } from 'react';

import { api, ApiError, CHANNELS } from '../api';
import type { Review } from '../types/api';
import { count, messages, time } from '../words';
import { Failure } from './Failure';
import { Phrases } from './Phrases';
import { ReviewCounts } from './ReviewCounts';
import { ReviewDifference } from './ReviewDifference';
import { ReviewSamples } from './ReviewSamples';
import { ReviewToAccept } from './ReviewToAccept';

/** On a phone the dialog takes the width there is, so that the last column of the counts can be seen. */
const PHONE = {
  m: { xs: 1, sm: 4 },
  width: { xs: 'calc(100% - 16px)', sm: 'calc(100% - 64px)' },
  maxHeight: { xs: 'calc(100% - 16px)', sm: 'calc(100% - 64px)' },
};

/**
 * Exactly what would be sent, before it is. The server keeps this list for
 * half an hour and sends it or nothing: when somebody has taken their consent
 * back in the meantime, the approval is refused and says who.
 */
export function ReviewDialog({
  campaign,
  review,
  loading,
  onAgain,
  onRefused,
  onClose,
  onApproved,
  onElsewhere,
}: {
  campaign: number;
  review: Review;
  /** Another one is on its way, and takes the place of this one unless this is closed. */
  loading: boolean;
  /** Opens a new review in the place of this one. */
  onAgain: () => void;
  /** What the page behind shows can be another campaign by now, and one that was approved when only the answer was lost. */
  onRefused: (why: unknown) => void;
  onClose: () => void;
  onApproved: () => void;
  /** Somebody has approved the campaign from another preview. */
  onElsewhere: () => void;
}) {
  const [accepted, setAccepted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  const changed = error instanceof ApiError ? error.changed : undefined;
  const over = error instanceof ApiError && error.code === 'review_over';
  // The box can be below the edge of what is shown, and then nothing else
  // would say why the button is off.
  const mustTick = review.to_accept.length > 0 && !accepted && !changed && !over && !busy;
  const reason = useId();
  const box = useRef<HTMLInputElement>(null);
  const channels = CHANNELS.filter((c) => review.channels[c]);
  const most = review.channels.sms?.most_parts ?? 0;
  const sending = Object.fromEntries(channels.map((c) => [c, review.channels[c]?.counts.sending ?? 0]));
  const offer = [
    review.audience.offer.discount,
    review.audience.offer.code && `kod ${review.audience.offer.code}`,
    review.audience.offer.ends && `son gün ${review.audience.offer.ends}`,
  ].filter(Boolean);

  const approve = async () => {
    setBusy(true);
    setError(undefined);
    try {
      await api.approve(campaign, review.id, accepted);
      onApproved();
    } catch (e) {
      setError(e);
      setBusy(false);
      if (e instanceof ApiError && e.code === 'approved_other') onElsewhere();
      else onRefused(e);
    }
  };

  return (
    <Dialog
      open
      onClose={busy ? undefined : onClose}
      maxWidth="md"
      fullWidth
      aria-labelledby="review-title"
      slotProps={{ paper: { sx: PHONE } }}
    >
      <DialogTitle id="review-title">Gönderilecek olan bu</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={3}>
          <Box>
            <Typography sx={{ whiteSpace: 'pre-line' }}>{review.audience.rule}</Typography>
            {offer.length > 0 && <Typography sx={{ mt: 1 }}>Teklif: {offer.join(', ')}</Typography>}
          </Box>
          {/* Once more next to the rule: here a phrase on the wrong condition can still be stopped. */}
          <Phrases audience={review.audience} />

          <ReviewCounts channels={review.channels} />

          <Box
            sx={{ display: 'grid', gap: 3, gridTemplateColumns: { xs: '1fr', sm: `repeat(${channels.length}, 1fr)` } }}
          >
            {channels.map((c) => (
              <ReviewSamples
                key={c}
                channel={c}
                typical={review.channels[c]?.typical}
                longest={review.channels[c]?.longest}
              />
            ))}
          </Box>

          {most > 1 && <Typography>Bir SMS en fazla {count(most)} SMS olarak ücretlenir.</Typography>}

          {review.to_accept.length > 0 && (
            <ReviewToAccept items={review.to_accept} accepted={accepted} box={box} onAccept={setAccepted} />
          )}
        </Stack>
      </DialogContent>
      {/* Outside of what scrolls, so that nobody has to look for the reason. */}
      {error !== undefined && (
        // It keeps its height: the list above gives way, and not the names in here.
        <Box sx={{ px: 3, pt: 2, maxHeight: '40vh', overflowY: 'auto', flexShrink: 0 }}>
          {changed && <ReviewDifference changed={changed} />}
          {over && (
            <Alert severity="warning">
              Bu önizlemenin süresi doldu ya da yerine yenisi açıldı. Hiçbir şey gönderilmedi.
            </Alert>
          )}
          {!changed && !over && <Failure error={error} />}
        </Box>
      )}
      <DialogActions sx={{ px: 3, py: 2, flexWrap: 'wrap', rowGap: 1 }}>
        <Box sx={{ mr: 'auto', width: { xs: '100%', sm: 'auto' } }}>
          <Typography variant="body2" color="textSecondary">
            {time(review.expires_at)} saatine kadar geçerli
          </Typography>
          {mustTick && (
            <Typography variant="body2">
              <span id={reason}>Önce listeyi görüp kutuyu işaretleyin.</span>{' '}
              <Button size="small" onClick={() => box.current?.focus()} sx={{ py: 0 }}>
                Listeye git
              </Button>
            </Typography>
          )}
        </Box>
        <Button onClick={onClose} disabled={busy}>
          Vazgeç
        </Button>
        {changed || over ? (
          <Button variant="contained" disabled={loading} onClick={onAgain}>
            Yeniden önizle
          </Button>
        ) : (
          <Button
            variant="contained"
            disabled={busy || (review.to_accept.length > 0 && !accepted)}
            aria-describedby={mustTick ? reason : undefined}
            onClick={() => void approve()}
          >
            {messages(sending)} gönder
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}
