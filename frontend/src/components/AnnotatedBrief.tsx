import Box from '@mui/material/Box';

import { cut } from '../cut';
import { penOf, PENS } from '../theme';
import type { Phrase } from '../types/api';
import { ROLE } from '../words';

/** The brief as the marketer wrote it, marked with what each part became. */
export function AnnotatedBrief({ brief, phrases }: { brief: string; phrases: Phrase[] }) {
  return (
    <Box
      component="p"
      sx={{
        fontSize: { xs: '1.25rem', md: '1.6rem' },
        lineHeight: 1.9,
        m: 0,
        maxWidth: '34em',
        whiteSpace: 'pre-wrap',
      }}
    >
      {cut(brief, phrases).map((piece, i) => {
        if (!piece.phrase) return <span key={i}>{piece.text}</span>;
        const pen = penOf(piece.phrase);
        const dropped = piece.phrase.resolution === 'dropped';
        return (
          <Box
            key={i}
            component="mark"
            title={dropped ? 'Bu ifade olmadan devam ediliyor' : ROLE[piece.phrase.role]}
            sx={{
              color: dropped ? 'text.secondary' : pen.ink,
              bgcolor: dropped ? 'transparent' : pen.paper,
              textDecoration: dropped
                ? 'line-through'
                : piece.phrase.open
                  ? `underline wavy ${PENS.open.ink} 2px`
                  : 'none',
              textUnderlineOffset: '0.25em',
              px: '0.15em',
              mx: '-0.05em',
              borderRadius: '0.2em 0.35em 0.15em 0.3em',
              boxDecorationBreak: 'clone',
              WebkitBoxDecorationBreak: 'clone',
            }}
          >
            {piece.text}
          </Box>
        );
      })}
    </Box>
  );
}
