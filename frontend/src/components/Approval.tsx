import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useState } from 'react';

import { api, ApiError, type Audience, type Campaign, type Reach, type Review } from '../api';
import { CHANNEL, count, UNSAVED } from '../words';
import { Failure } from './Failure';
import { ReviewDialog } from './ReviewDialog';

/** What was said about one version of an audience before its approval. */
interface Said {
  version: number;
  everyone?: boolean;
  asked?: boolean;
  error?: unknown;
  /** The error is about the version before this one, and goes with the next. */
  carried?: boolean;
}

const moved = (error: unknown) => error instanceof ApiError && error.code === 'moved';

/** The way to the preview, and what has to be done before it. */
export function Approval({
  campaign,
  audience,
  unsaved,
  everybody,
  reach,
  onRefused,
  onChanged,
  onApproved,
  onElsewhere,
}: {
  campaign: Campaign;
  audience: Audience;
  unsaved: boolean;
  /** The audience is every customer or nearly: by its scope, or because the rule leaves hardly anybody out. */
  everybody: boolean;
  reach: Reach | undefined;
  /** The customers can be others than when they were counted, and then everybody needs the word. */
  onRefused: () => void;
  /** What the page shows is not what the campaign has any more, and why nothing was sent. */
  onChanged: (why: unknown) => Promise<void>;
  onApproved: () => void;
  onElsewhere: () => void;
}) {
  const [review, setReview] = useState<Review>();
  const [busy, setBusy] = useState(false);
  // Another audience is another decision, so what was said about one version
  // of it is forgotten with the next: the word for everyone, that the server
  // has asked for it, and what went wrong. Only that it has moved is still
  // told at the version that came of it.
  const version = campaign.version ?? 0;
  const [said, setSaid] = useState<Said>({ version });
  if (said.version !== version) {
    setSaid({ version, ...(moved(said.error) && !said.carried && { error: said.error, carried: true }) });
  }
  const { everyone = false, asked = false, error }: Partial<Said> = said.version === version ? said : {};
  const say = (more: Partial<Said>) => setSaid((s) => ({ ...(s.version === version ? s : {}), ...more, version }));

  // Also when the server has just said so and the numbers could not be loaded.
  const needsWord = everybody || asked;
  const missing = audience.channels.filter((c) => !campaign.texts[c]?.current).map((c) => CHANNEL[c]);
  const why = audience.criteria.some((p) => p.open)
    ? 'Önce karar bekleyen ifadeye karar verin.'
    : missing.length > 0
      ? `Önce ${missing.join(' ve ')} metnini yazdırın.`
      : unsaved
        ? UNSAVED
        : needsWord && !everyone
          ? 'Önce yukarıdaki kutuyu işaretleyin.'
          : undefined;

  const open = async () => {
    setBusy(true);
    say({ error: undefined, carried: undefined });
    try {
      setReview(await api.review(campaign.id, version, needsWord && everyone));
    } catch (e) {
      setReview(undefined);
      const code = e instanceof ApiError ? e.code : undefined;
      say({ error: e, ...(code === 'everyone' && { asked: true }) });
      if (code === 'approved' || code === 'moved') await onChanged(e);
      else onRefused();
    }
    setBusy(false);
  };

  return (
    <Box component="section" aria-labelledby="approval">
      <Typography variant="h2" id="approval" sx={{ mb: 1 }}>
        Gönderim
      </Typography>
      <Typography sx={{ mb: 1.5 }}>
        Önce kimin hangi mesajı alacağını görürsünüz. Siz onaylamadan hiçbir şey gönderilmez.
      </Typography>
      {needsWord && (
        <Box>
          <FormControlLabel
            control={<Checkbox checked={everyone} onChange={(e) => say({ everyone: e.target.checked })} />}
            label={
              audience.segment.scope === 'everyone' || (reach && reach.matched === reach.customers)
                ? 'Kitle bütün müşteriler, bunu istiyorum'
                : reach?.everyone
                  ? `Kitle neredeyse herkes: ${count(reach.customers)} müşteriden ${count(reach.matched)} müşteri. Bunu istiyorum`
                  : 'Kitle neredeyse herkes, bunu istiyorum'
            }
          />
        </Box>
      )}
      <Stack direction="row" sx={{ gap: 2, alignItems: 'center', flexWrap: 'wrap' }}>
        <Button variant="contained" disabled={busy || why !== undefined} onClick={() => void open()}>
          Önizle ve onayla
        </Button>
        {why && <Typography color="textSecondary">{why}</Typography>}
      </Stack>
      <Failure error={error} onClose={() => say({ error: undefined })} />
      {review && (
        <ReviewDialog
          // Another review is another decision: nothing stays ticked.
          key={review.id}
          campaign={campaign.id}
          review={review}
          onAgain={() => void open()}
          onEdited={(why) => void onChanged(why)}
          onClose={() => setReview(undefined)}
          onApproved={onApproved}
          onElsewhere={onElsewhere}
        />
      )}
    </Box>
  );
}
