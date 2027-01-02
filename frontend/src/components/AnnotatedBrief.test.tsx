import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { cut } from '../cut';
import type { Phrase } from '../types/api';
import { AnnotatedBrief } from './AnnotatedBrief';

const phrase = (source_phrase: string, rest: Partial<Phrase> = {}): Phrase => ({
  source_phrase,
  role: 'audience',
  note: '',
  condition_ids: ['c1'],
  verdict: 'mapped',
  open: false,
  ...rest,
});

const marked = (brief: string, ...phrases: Phrase[]) =>
  cut(brief, phrases)
    .filter((p) => p.phrase)
    .map((p) => p.text);

describe('cut', () => {
  it('gives the brief back whole, whatever is marked in it', () => {
    const brief = "İzmir'deki üyelere, İzmir'deki üyelere %20 indirim";
    const pieces = cut(brief, [
      phrase("İzmir'deki"),
      phrase('üyelere'),
      phrase('%20 indirim', { role: 'offer' }),
      phrase('nowhere'),
    ]);
    expect(pieces.map((p) => p.text).join('')).toBe(brief);
    expect(pieces.filter((p) => p.phrase).map((p) => p.text)).toEqual(["İzmir'deki", 'üyelere', '%20 indirim']);
  });

  it('finds a phrase with another i or another apostrophe, as the server does', () => {
    expect(marked('İzmir’deki kadınlara', phrase("Izmir'deki"), phrase('kadinlara'))).toEqual([
      'İzmir’deki',
      'kadınlara',
    ]);
  });

  it('finds a phrase across a line break or two spaces, as the server does', () => {
    expect(marked('podcast\n  dinleyen üyelere', phrase('podcast dinleyen'), phrase('üyelere'))).toEqual([
      'podcast\n  dinleyen',
      'üyelere',
    ]);
  });

  it('finds a phrase that is written with signs of their own over the letters', () => {
    // "ş" as an s and a cedilla, and "i̇" as an i and a dot.
    expect(marked('Eskis\u0327ehir’deki', phrase("Eskişehir'deki"))).toEqual(['Eskişehir’deki']);
    expect(marked('i\u0307zmirli üyeler', phrase('İzmirli'))).toEqual(['i\u0307zmirli']);
    expect(marked('🎉 gold üyeler', phrase('gold'))).toEqual(['gold']);
  });

  it('gives a phrase that stands there twice two places, and never one stretch to two', () => {
    expect(marked('gold ve gold', phrase('gold'), phrase('gold'), phrase('gold'))).toEqual(['gold', 'gold']);
    expect(marked('silver üyelere', phrase('üyelere'), phrase('silver üyelere'))).toEqual(['silver üyelere']);
  });
});

it('says what a marked phrase is, and that one is left out', () => {
  render(
    <AnnotatedBrief
      brief="Bursa'daki podcast dinleyenlere"
      phrases={[
        phrase("Bursa'daki"),
        phrase('podcast dinleyenlere', { verdict: 'unsupported', resolution: 'dropped' }),
      ]}
    />,
  );
  expect(screen.getByText("Bursa'daki")).toHaveAttribute('title', 'Kitle');
  expect(screen.getByText('podcast dinleyenlere')).toHaveAttribute('title', 'Bu ifade olmadan devam ediliyor');
});
