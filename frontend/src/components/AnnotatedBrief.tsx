import Box from '@mui/material/Box';

import type { Phrase } from '../api';
import { PENS, penOf } from '../theme';
import { ROLE } from '../words';

export interface Piece {
  text: string;
  phrase?: Phrase;
}

// The server finds a phrase in the brief with every i and every apostrophe
// read as one, and any run of space as one. The page looks the same way, or
// a phrase that the server found would stay unmarked here.
const same = (s: string) =>
  s
    .replace(/[İIıi]/g, 'i')
    .replace(/[’‘`´ʼ′]/g, "'")
    .replace(/[“”„«»″]/g, '"');

/**
 * Cuts a brief into the stretches that its phrases take and what is between
 * them. A phrase that stands there twice takes the first free place; one that
 * is not found, or lies over another one, is left out here and is still in
 * the list below the brief.
 */
export function cut(brief: string, phrases: Phrase[]): Piece[] {
  const text = same(brief);
  const taken: { from: number; to: number; phrase: Phrase }[] = [];
  for (const phrase of [...phrases].sort((a, b) => b.source_phrase.length - a.source_phrase.length)) {
    const words = same(phrase.source_phrase).trim();
    if (words === '') continue;
    // The letters above stand for one letter each, so places are the same in both.
    for (let from = text.indexOf(words); from >= 0; from = text.indexOf(words, from + 1)) {
      const to = from + words.length;
      if (!taken.some((t) => from < t.to && t.from < to)) {
        taken.push({ from, to, phrase });
        break;
      }
    }
  }
  taken.sort((a, b) => a.from - b.from);
  const pieces: Piece[] = [];
  let at = 0;
  for (const { from, to, phrase } of taken) {
    if (from > at) pieces.push({ text: brief.slice(at, from) });
    pieces.push({ text: brief.slice(from, to), phrase });
    at = to;
  }
  if (at < brief.length) pieces.push({ text: brief.slice(at) });
  return pieces;
}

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
