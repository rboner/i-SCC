import { expect, it } from 'vitest';

import { ApiError } from './api';
import { explain, tooLong } from './words';

// The codes of backend/internal/api, and the one of a stream that ends too soon. A new one belongs here and in words.ts.
const CODES =
  'approved approved_other changed cut_off everyone faulty_text given_up invalid key_refused moved no_answer nobody not_accepted not_found not_ready other_name other_site review_over unreadable writing';

it('has words of its own for every code of the API', () => {
  const titles = CODES.split(' ').map((code) => explain(new ApiError(409, code, '')).title);
  expect(new Set([...titles, explain(new ApiError(500, 'failed', '')).title]).size).toBe(titles.length + 1);
});

it('counts a brief as the server does: whole characters, without the space around them', () => {
  expect(tooLong(` ${'ş'.repeat(1998)}😀😀\n`, { brief: 2000 })).toBeUndefined();
  expect(tooLong('ş'.repeat(2001), { brief: 2000 })).toBe('Brief en fazla 2.000 karakter olabilir, bu 2.001 karakter.');
  // Until the limit is known the server is the one that says no.
  expect(tooLong('ş'.repeat(2001), undefined)).toBeUndefined();
});
