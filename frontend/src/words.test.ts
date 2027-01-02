import { expect, it } from 'vitest';

import { ApiError } from './api';
import { explain } from './words';

// The codes of backend/internal/api, and the one of a stream that ends too soon. A new one belongs here and in words.ts.
const CODES =
  'approved approved_other changed cut_off everyone faulty_text given_up invalid key_refused moved no_answer nobody not_accepted not_found not_ready other_name other_site review_over unreadable writing';

it('has words of its own for every code of the API', () => {
  const titles = CODES.split(' ').map((code) => explain(new ApiError(409, code, '')).title);
  expect(new Set([...titles, explain(new ApiError(500, 'failed', '')).title]).size).toBe(titles.length + 1);
});
