import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Typography from '@mui/material/Typography';

import { penOf } from '../theme';
import type { Audience, Phrase } from '../types/api';
import { ROLE } from '../words';

/**
 * Every phrase of the brief and what became of it. A phrase about the
 * audience shows the condition it points to, in the words that the server
 * writes from the rule, so that a phrase on the wrong condition can be seen.
 */
export function Phrases({
  audience,
  busy,
  onDrop,
}: {
  audience: Audience;
  busy?: boolean;
  /** Goes on without a phrase. Without it the phrases can only be read. */
  onDrop?: (index: number) => void;
}) {
  if (audience.criteria.length === 0) return null;
  return (
    <Box
      component="ul"
      aria-label="Brief'teki ifadeler"
      sx={{ listStyle: 'none', p: 0, m: 0, display: 'grid', gap: 1.25 }}
    >
      {audience.criteria.map((phrase, index) => (
        <Box
          component="li"
          key={index}
          tabIndex={-1}
          sx={{
            display: 'grid',
            gridTemplateColumns: { xs: '1fr', sm: 'minmax(180px, 38%) 1fr' },
            columnGap: 2,
            alignItems: 'baseline',
          }}
        >
          <Box>
            <Box
              component="span"
              sx={{ bgcolor: penOf(phrase).paper, color: penOf(phrase).ink, px: 0.75, py: 0.25, borderRadius: 0.75 }}
            >
              {phrase.source_phrase}
            </Box>
          </Box>
          <Box>
            <Meaning phrase={phrase} conditions={audience.conditions} />
            {phrase.open && onDrop && (
              <Button
                size="small"
                color="error"
                disabled={busy}
                onClick={(e) => {
                  // The button goes, and the line stays: that is where the keyboard is afterwards.
                  e.currentTarget.closest('li')?.focus();
                  onDrop(index);
                }}
                sx={{ ml: -0.5 }}
              >
                Bu ifade olmadan devam et
              </Button>
            )}
          </Box>
        </Box>
      ))}
    </Box>
  );
}

function Meaning({ phrase, conditions }: { phrase: Phrase; conditions: Record<string, string> }) {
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
