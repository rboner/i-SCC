import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useEffect, useRef, useState } from 'react';

import { api, ApiError } from '../api';
import type { Audience, Campaign, Review } from '../types/api';
import { CHANNEL, UNSAVED } from '../words';
import { Failure } from './Failure';
import { ReviewDialog } from './ReviewDialog';

/** The way to the preview, and what has to be done before it. */
export function Approval({
  campaign,
  audience,
  unsaved,
  everybody,
  onRefused,
  onApproved,
}: {
  campaign: Campaign;
  audience: Audience;
  unsaved: boolean;
  /** The audience is every customer: by its scope, or because the rule leaves nobody out. */
  everybody: boolean;
  /** The customers can be others than when they were counted, and the campaign another one than it was. */
  onRefused: (why: unknown) => void;
  onApproved: (already: boolean) => void;
}) {
  const [review, setReview] = useState<Review>();
  // The version of the audience that somebody meant everybody by. Another one is asked about again.
  const [meant, setMeant] = useState<number>();
  const everyone = meant !== undefined && meant === campaign.version;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  // Somebody does something about it, or about something else.
  if (unsaved && error !== undefined) setError(undefined);

  const missing = audience.channels.filter((c) => !campaign.texts[c]?.current).map((c) => CHANNEL[c]);
  const why = audience.criteria.some((p) => p.open)
    ? 'Önce karar bekleyen ifadeye karar verin.'
    : missing.length > 0
      ? `Önce ${missing.join(' ve ')} metnini yazdırın.`
      : unsaved
        ? UNSAVED
        : undefined;

  // The newest question for a preview. Whoever closes the dialog waits for none.
  const question = useRef(0);
  // What is typed while it is on its way is not in it, and would be gone with an approval.
  const isTyped = useRef(unsaved);
  useEffect(() => {
    isTyped.current = unsaved;
  }, [unsaved]);
  const open = async () => {
    const mine = ++question.current;
    const isLate = () => mine !== question.current;
    setBusy(true);
    setError(undefined);
    try {
      const next = await api.review(campaign.id, everybody && everyone);
      if (isLate()) return;
      setReview(isTyped.current ? undefined : next);
    } catch (e) {
      if (isLate()) return;
      setReview(undefined);
      setError(e);
      // Without an answer there is nothing new to load.
      if (e instanceof ApiError) onRefused(e);
    }
    setBusy(false);
  };
  const close = () => {
    question.current++;
    setBusy(false);
    setReview(undefined);
  };

  return (
    <Box component="section" aria-labelledby="approval">
      <Typography variant="h2" id="approval" sx={{ mb: 1 }}>
        Gönderim
      </Typography>
      <Typography sx={{ mb: 1.5 }}>
        Önce kimin hangi mesajı alacağını görürsünüz. Siz onaylamadan hiçbir şey gönderilmez.
      </Typography>
      {everybody && (
        <Box>
          <FormControlLabel
            control={
              <Checkbox
                checked={everyone}
                onChange={(e) => setMeant(e.target.checked ? campaign.version : undefined)}
              />
            }
            label="Kitle bütün müşteriler, bunu istiyorum"
          />
        </Box>
      )}
      <Stack direction="row" sx={{ gap: 2, alignItems: 'center', flexWrap: 'wrap' }}>
        <Button
          variant="contained"
          disabled={busy || why !== undefined || (everybody && !everyone)}
          onClick={() => void open()}
        >
          Önizle ve onayla
        </Button>
        {why && <Typography color="textSecondary">{why}</Typography>}
      </Stack>
      <Failure error={error} onClose={() => setError(undefined)} />
      {review && (
        <ReviewDialog
          // Another review is another decision: nothing stays ticked.
          key={review.id}
          campaign={campaign.id}
          review={review}
          loading={busy}
          onAgain={() => void open()}
          onRefused={onRefused}
          onClose={close}
          onApproved={onApproved}
        />
      )}
    </Box>
  );
}
