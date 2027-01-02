import { expect, it } from 'vitest';

import { penOf } from './theme';
import type { Phrase } from './types/api';

const phrase: Phrase = {
  source_phrase: 'podcast dinleyen',
  role: 'audience',
  note: '',
  condition_ids: [],
  verdict: 'unsupported',
  open: false,
};

it('marks a phrase that waits for a decision in another colour than one that does not', () => {
  const waiting = penOf({ ...phrase, open: true });
  expect(waiting).not.toEqual(penOf(phrase));
  // Whatever it is about: it is one colour to look for.
  expect(penOf({ ...phrase, role: 'offer', open: true })).toEqual(waiting);
  expect(penOf({ ...phrase, role: 'offer' })).not.toEqual(penOf(phrase));
});
