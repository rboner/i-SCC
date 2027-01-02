import Alert from '@mui/material/Alert';
import Typography from '@mui/material/Typography';

import type { Changed } from '../types/api';
import { CHANNEL, count } from '../words';

/** What has changed since the review was opened, by name. */
export function ReviewDifference({ changed }: { changed: Changed }) {
  const names = (people: Changed['left'], n: number) => {
    const shown = people.map((p) => `${p.name} (${CHANNEL[p.channel]})`).join(', ');
    return n > people.length ? `${shown} ve ${count(n - people.length)} mesaj daha` : shown;
  };
  return (
    <Alert severity="warning" role="alert">
      <Typography sx={{ fontWeight: 600 }}>Önizlemeden sonra değişti, hiçbir şey gönderilmedi.</Typography>
      {changed.left_count > 0 && <Typography>Artık almayacak: {names(changed.left, changed.left_count)}</Typography>}
      {changed.joined_count > 0 && <Typography>Yeni eklenen: {names(changed.joined, changed.joined_count)}</Typography>}
      {changed.texts > 0 && <Typography>{count(changed.texts)} kişinin metni değişti.</Typography>}
      {changed.edited && <Typography>Kampanyanın kitlesi, teklifi ya da metni düzenlendi.</Typography>}
      {changed.everyone && (
        <Typography>
          {changed.everyone_now
            ? 'Kitle artık bütün müşteriler ya da neredeyse hepsi. Kuralı yeniden okuyun.'
            : 'Kitle artık neredeyse herkes değil. Kuralı yeniden okuyun.'}
        </Typography>
      )}
    </Alert>
  );
}
