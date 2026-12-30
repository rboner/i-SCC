import Box from '@mui/material/Box';

import type { Phrase } from '../api';
import { PENS, penOf } from '../theme';
import { ROLE } from '../words';

export interface Piece {
  text: string;
  phrase?: Phrase;
}

/**
 * A text in the form in which the server looks for a phrase in a brief: every
 * i, every apostrophe and every quotation mark as one, and any run of space as
 * one. A phrase that the server found would stay unmarked here otherwise. `at`
 * says for each letter where it stands in the text.
 */
function spell(text: string): { letters: string[]; at: number[] } {
  const letters: string[] = [];
  const at: number[] = [];
  let place = 0;
  for (const letter of text) {
    const as = letter
      .replace(/[İIıi]/, 'i')
      .replace(/[’‘`´ʼ′]/, "'")
      .replace(/[“”„«»″]/, '"')
      .replace(/\s/, ' ');
    // Some programs write "i̇": an i and a dot of its own.
    const silent = as === '\u0307' || (as === ' ' && (letters.at(-1) ?? ' ') === ' ');
    if (!silent) {
      letters.push(as);
      at.push(place);
    }
    place += letter.length;
  }
  if (letters.at(-1) === ' ') {
    letters.pop();
    at.pop();
  }
  at.push(place);
  return { letters, at };
}

const find = (letters: string[], words: string[], from: number): number => {
  for (let i = from; i + words.length <= letters.length; i++) {
    if (words.every((w, k) => letters[i + k] === w)) return i;
  }
  return -1;
};

/**
 * Cuts a brief into the stretches that its phrases take and what is between
 * them. A phrase that stands there twice takes the first free place; one that
 * is not found, or lies over another one, is left out here and is still in
 * the list below the brief.
 */
export function cut(brief: string, phrases: Phrase[]): Piece[] {
  // The server looks in this form of Unicode, which looks no different.
  brief = brief.normalize('NFC');
  const { letters, at: places } = spell(brief);
  const taken: { from: number; to: number; phrase: Phrase }[] = [];
  for (const phrase of [...phrases].sort((a, b) => b.source_phrase.length - a.source_phrase.length)) {
    const words = spell(phrase.source_phrase.normalize('NFC')).letters;
    if (words.length === 0) continue;
    for (let i = find(letters, words, 0); i >= 0; i = find(letters, words, i + 1)) {
      const from = places[i] ?? 0;
      // Up to the end of the last letter, and not to the next one: what is between them is no part of it.
      const last = places[i + words.length - 1] ?? 0;
      const to = last + String.fromCodePoint(brief.codePointAt(last) ?? 32).length;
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
