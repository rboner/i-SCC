import { afterEach, describe, expect, it, vi } from 'vitest';

import { api, ApiError, generate, splitEvents } from './api';
import type { WritingEvent } from './types/api';

afterEach(() => vi.unstubAllGlobals());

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
