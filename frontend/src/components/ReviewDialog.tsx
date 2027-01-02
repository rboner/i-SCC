import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import { useState } from 'react';

import { api, ApiError, CHANNELS } from '../api';
import type { Changed, Channel, Review, Sample } from '../types/api';
import { CHANNEL, count, messages, time } from '../words';
import { Failure } from './Failure';
import { Phrases } from './Phrases';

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
  onAgain,
  onClose,
  onApproved,
}: {
  campaign: number;
  review: Review;
  /** Opens a new review in the place of this one. */
  onAgain: () => void;
  onClose: () => void;
  onApproved: () => void;
}) {
  const [accepted, setAccepted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  const changed = error instanceof ApiError ? error.changed : undefined;
  const over = error instanceof ApiError && error.code === 'review_over';
  const channels = CHANNELS.filter((c) => review.channels[c]);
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

          <Table size="small" aria-label="Kanal başına kişi sayıları" sx={{ '& th, & td': { px: { xs: 0.5, sm: 2 } } }}>
            <TableHead>
              <TableRow>
                <TableCell>Kanal</TableCell>
                <TableCell align="right">Kurala uyan</TableCell>
                <TableCell align="right">Adresi yok</TableCell>
                <TableCell align="right">İzni yok</TableCell>
                <TableCell align="right">Aynı adres</TableCell>
                <TableCell align="right">Alacak</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {channels.map((c) => {
                const n = review.channels[c]?.counts;
                return (
                  n && (
                    <TableRow key={c}>
                      <TableCell component="th" scope="row">
                        {CHANNEL[c]}
                      </TableCell>
                      <TableCell align="right">{count(n.matched)}</TableCell>
                      <TableCell align="right">{count(n.no_address)}</TableCell>
                      <TableCell align="right">{count(n.no_consent)}</TableCell>
                      <TableCell align="right">{count(n.duplicate)}</TableCell>
                      <TableCell align="right" sx={{ fontWeight: 600 }}>
                        {count(n.sending)}
                      </TableCell>
                    </TableRow>
                  )
                );
              })}
            </TableBody>
          </Table>

          <Box
            sx={{ display: 'grid', gap: 3, gridTemplateColumns: { xs: '1fr', sm: `repeat(${channels.length}, 1fr)` } }}
          >
            {channels.map((c) => (
              <Samples
                key={c}
                channel={c}
                typical={review.channels[c]?.typical}
                longest={review.channels[c]?.longest}
              />
            ))}
          </Box>

          {review.to_accept.length > 0 && (
            <Alert severity="warning" icon={false}>
              <Typography sx={{ fontWeight: 600 }}>Göndermeden önce görmeniz gerekenler</Typography>
              <ul style={{ margin: '4px 0 8px', paddingLeft: 20 }}>
                {review.to_accept.map((item, i) => (
                  <li key={i}>{item.text}</li>
                ))}
              </ul>
              <FormControlLabel
                control={<Checkbox checked={accepted} onChange={(e) => setAccepted(e.target.checked)} />}
                label="Hepsini gördüm, bu hâliyle gönderilsin"
              />
            </Alert>
          )}
        </Stack>
      </DialogContent>
      {/* Outside of what scrolls, so that nobody has to look for the reason. */}
      {error !== undefined && (
        // It keeps its height: the list above gives way, and not the names in here.
        <Box sx={{ px: 3, pt: 2, maxHeight: '40vh', overflowY: 'auto', flexShrink: 0 }}>
          {changed && <Difference changed={changed} />}
          {over && (
            <Alert severity="warning">
              Bu önizlemenin süresi doldu ya da yerine yenisi açıldı. Hiçbir şey gönderilmedi.
            </Alert>
          )}
          {!changed && !over && <Failure error={error} />}
        </Box>
      )}
      <DialogActions sx={{ px: 3, py: 2, flexWrap: 'wrap', rowGap: 1 }}>
        <Typography variant="body2" color="textSecondary" sx={{ mr: 'auto', width: { xs: '100%', sm: 'auto' } }}>
          {time(review.expires_at)} saatine kadar geçerli
        </Typography>
        <Button onClick={onClose} disabled={busy}>
          Vazgeç
        </Button>
        {changed || over ? (
          <Button variant="contained" onClick={onAgain}>
            Yeniden önizle
          </Button>
        ) : (
          <Button
            variant="contained"
            disabled={busy || (review.to_accept.length > 0 && !accepted)}
            onClick={() => void approve()}
          >
            {messages(sending)} gönder
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}

function Samples({
  channel,
  typical,
  longest,
}: {
  channel: Channel;
  typical: Sample | null | undefined;
  longest: Sample | null | undefined;
}) {
  const all = [
    { what: 'Orta uzunlukta', sample: typical },
    ...(longest && (longest.body !== typical?.body || longest.subject !== typical.subject)
      ? [{ what: 'En uzunu', sample: longest }]
      : []),
  ];
  return (
    <Stack spacing={2}>
      {all.map(
        ({ what, sample }) =>
          sample && (
            <Box key={what}>
              <Typography variant="body2" color="textSecondary">
                {CHANNEL[channel]}, {what.toLocaleLowerCase('tr-TR')}
                {sample.parts !== undefined && `: ${count(sample.letters)} karakter, ${count(sample.parts)} SMS`}
              </Typography>
              {sample.subject && <Typography sx={{ fontWeight: 600 }}>{sample.subject}</Typography>}
              <Typography sx={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{sample.body}</Typography>
            </Box>
          ),
      )}
    </Stack>
  );
}

function Difference({ changed }: { changed: Changed }) {
  const names = (people: Changed['left'], n: number) => {
    const shown = people.map((p) => `${p.name} (${CHANNEL[p.channel]})`).join(', ');
    return n > people.length ? `${shown} ve ${count(n - people.length)} kişi daha` : shown;
  };
  return (
    <Alert severity="warning" role="alert">
      <Typography sx={{ fontWeight: 600 }}>Önizlemeden sonra değişti, hiçbir şey gönderilmedi.</Typography>
      {changed.left_count > 0 && <Typography>Artık almayacak: {names(changed.left, changed.left_count)}</Typography>}
      {changed.joined_count > 0 && <Typography>Yeni eklenen: {names(changed.joined, changed.joined_count)}</Typography>}
      {changed.texts > 0 && <Typography>{count(changed.texts)} kişinin metni değişti.</Typography>}
      {changed.edited && <Typography>Kampanyanın kitlesi, teklifi ya da metni düzenlendi.</Typography>}
      {changed.everyone && (
        <Typography>Kitle artık bütün müşteriler ya da artık herkes değil. Kuralı yeniden okuyun.</Typography>
      )}
    </Alert>
  );
}
