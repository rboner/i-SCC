import Typography from '@mui/material/Typography';

import type { Phrase } from '../types/api';
import { ROLE } from '../words';

/** What became of one phrase. */
export function PhraseMeaning({ phrase, conditions }: { phrase: Phrase; conditions: Record<string, string> }) {
  if (phrase.resolution === 'dropped') {
    return <Typography color="textSecondary">Bu ifade olmadan devam ediliyor.</Typography>;
  }
  if (phrase.role !== 'audience' && !phrase.open)
    return <Typography color="textSecondary">{ROLE[phrase.role]}</Typography>;
  if (phrase.open) {
    const why = {
      unsupported: 'Kural bunu ifade edemiyor.',
      unclear: 'Birden çok şey anlamına gelebilir.',
      mapped: 'Bu ifadenin koşulu artık kuralda yok.',
      '': 'Bu ifade bir karar bekliyor.',
    }[phrase.verdict];
    return (
      <Typography>
        {why} {phrase.verdict !== 'mapped' && phrase.note}
      </Typography>
    );
  }
  return (
    <>
      {(phrase.condition_ids ?? []).map((id) => (
        <Typography key={id}>{conditions[id] ?? 'Bu koşul artık kuralda yok.'}</Typography>
      ))}
    </>
  );
}
