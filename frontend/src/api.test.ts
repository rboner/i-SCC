import { afterEach, describe, expect, it, vi } from 'vitest';

import { api, ApiError, generate, mayHaveChanged, readBrief, splitEvents } from './api';
import type { WritingEvent } from './types/api';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const delta = 'event: delta\ndata: {"field":"body","text":"Merhaba"}\n\n';
const final =
  'event: final\ndata: {"outcome":"ready","version":1,"current":true,"subject":"","body":"Merhaba","problems":[]}\n\n';

/** An answer whose body arrives in these pieces of bytes. */
const streamed = (...pieces: Uint8Array[]) =>
  new Response(
    new ReadableStream({
      start(controller) {
        pieces.forEach((p) => controller.enqueue(p));
        controller.close();
      },
    }),
  );
const bytes = (s: string) => new TextEncoder().encode(s);

describe('splitEvents', () => {
  it('keeps what is not whole for later', () => {
    const { events, rest } = splitEvents(delta + final.slice(0, 20));
    expect(events).toEqual([{ kind: 'delta', field: 'body', text: 'Merhaba' }]);
    expect(rest).toBe(final.slice(0, 20));
  });

  it('knows the three kinds and passes over others', () => {
    const { events } = splitEvents(
      `event: repair\ndata: {"reasons":["çok uzun"]}\n\nevent: later\ndata: {}\n\n${final}`,
    );
    expect(events.map((e) => e.kind)).toEqual(['repair', 'final']);
  });
});

describe('generate', () => {
  it('puts letters together that were cut in two on the way', async () => {
    const all = bytes('event: delta\ndata: {"field":"body","text":"şğı"}\n\n' + final);
    const inside = all.indexOf(0xc5) + 1; // after the first half of "ş"
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(streamed(all.slice(0, inside), all.slice(inside))));
    const seen: WritingEvent[] = [];
    await generate(1, 'sms', (e) => seen.push(e), new AbortController().signal);
    expect(seen[0]).toEqual({ kind: 'delta', field: 'body', text: 'şğı' });
    expect(seen[1]?.kind).toBe('final');
  });

  it('fails when the connection ends before the text does', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(streamed(bytes(delta))));
    await expect(generate(1, 'sms', () => undefined, new AbortController().signal)).rejects.toMatchObject({
      code: 'cut_off',
    });
  });
});

describe('a call that is never answered', () => {
  const silent = () =>
    vi.stubGlobal('fetch', (_: string, { signal }: { signal: AbortSignal }) => {
      return new Promise<Response>((_, fail) => signal.addEventListener('abort', () => fail(new Error('given up'))));
    });

  it.each([
    ['one that reads', 15, () => api.read(1)],
    ['one that changes something', 60, () => api.approve(1, 2, true)],
    ['the reading of a brief', 300, () => readBrief(1, 'x', true)],
    ['the writing of a text', 300, () => generate(1, 'sms', () => undefined, new AbortController().signal)],
  ])('is given up in the end: %s', async (_, seconds, call) => {
    vi.useFakeTimers();
    silent();
    let end: unknown;
    void call().catch((e: unknown) => (end = e));
    await vi.advanceTimersByTimeAsync(seconds * 1000 - 1);
    expect(end).toBeUndefined();
    await vi.advanceTimersByTimeAsync(1);
    expect(end).toBeInstanceOf(Error);
    // Nobody knows what the server did with it.
    expect(mayHaveChanged(end)).toBe(true);
  });

  it('is given up at once by who asked', async () => {
    silent();
    const stop = new AbortController();
    const end = api.read(1, stop.signal).catch((e: unknown) => e);
    stop.abort();
    expect(await end).toBeInstanceOf(Error);
  });
});

describe('a refused call', () => {
  it('carries what the API says', async () => {
    const changed = { left: [], left_count: 0, joined: [], joined_count: 0, texts: 2, edited: false, everyone: false };
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(Response.json({ error: 'x', code: 'changed', changed }, { status: 409 })),
    );
    const error = await api.approve(1, 2, true).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 409, code: 'changed', changed });
  });

  it('is an error also when a proxy answers and not the API', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('<html>', { status: 502 })));
    await expect(api.read(1)).rejects.toMatchObject({ status: 502, code: '' });
  });
});
