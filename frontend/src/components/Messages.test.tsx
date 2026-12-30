import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, it, vi } from 'vitest';

import type { Campaign, Catalog, Text } from '../api';
import { Messages } from './Messages';

const catalog: Catalog = {
  values: {},
  most: { age: 120, within_days: 365, min_count: 1000 },
  text: {
    sms: 160,
    subject: 80,
    first_name: '{{first_name}}',
    neutral: 'Değerli müşterimiz',
    opt_out: '\nRET yaz',
    store: '\nMağaza',
  },
};
const written = (rest: Partial<Text>): Text => ({
  channel: 'sms',
  version: 1,
  status: 'ready',
  origin: 'model',
  subject: '',
  body: 'Merhaba {{first_name}}',
  stale: false,
  problems: [],
  warnings: [],
  ...rest,
});
const withText = (current: Text | null, last = current): Campaign => ({
  id: 1,
  brief: 'b',
  status: 'draft',
  rule: 'r',
  version: 2,
  texts: { sms: { current, last } },
});

let send: (event: string, data: unknown) => void;
let end: () => void;
const asked = vi.fn();

beforeEach(() => {
  asked.mockClear();
  vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
    asked(`${init?.method ?? 'GET'} ${path}`);
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        send = (event, data) =>
          controller.enqueue(new TextEncoder().encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`));
        end = () => controller.close();
      },
    });
    return Promise.resolve(new Response(body));
  });
});

const show = (campaign: Campaign, onChange = vi.fn(() => Promise.resolve())) => {
  const page = render(
    <Messages campaign={campaign} channels={['sms']} waits={false} catalog={catalog} onChange={onChange} />,
  );
  return {
    onChange,
    again: (next: Campaign) =>
      page.rerender(
        <Messages campaign={next} channels={['sms']} waits={false} catalog={catalog} onChange={onChange} />,
      ),
  };
};

it('shows a text while it arrives, why it is written again, and then the one of the server', async () => {
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => send('delta', { field: 'body', text: 'Merhaba ' }));
  act(() => send('delta', { field: 'body', text: 'uzun' }));
  expect(await screen.findByText('Merhaba uzun')).toBeInTheDocument();
  act(() => send('repair', { reasons: ['SMS çok uzun.'] }));
  expect(await screen.findByText(/Yeniden yazılıyor\. SMS çok uzun\./)).toBeInTheDocument();
  // Of the first try nothing is left.
  expect(screen.queryByText('Merhaba uzun')).not.toBeInTheDocument();
  act(() => send('final', { outcome: 'ready', current: true, subject: '', body: 'Merhaba', problems: [] }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(written({ body: 'Merhaba {{first_name}}, kısa' })));
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}, kısa');
  expect(screen.getByText(/Merhaba Ayşe, kısa/)).toBeInTheDocument();
});

it('asks before it writes over what a person wrote', async () => {
  show(withText(written({ origin: 'human', stale: true })));
  expect(screen.getByText(/başka bir kitle ya da teklif için yazıldı/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  expect(asked).not.toHaveBeenCalled();
  await userEvent.click(await screen.findByRole('button', { name: 'Yenisini yazdır' }));
  expect(asked).toHaveBeenCalledWith('POST /api/campaigns/1/content/sms/generate');
});

it('leaves a text alone that is up to date', () => {
  show(withText(written({})));
  expect(screen.queryByRole('button', { name: /metinleri/i })).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Yeniden yazdır' })).toBeInTheDocument();
});

it('shows a text that failed with its reasons, to be corrected', () => {
  const failed = written({
    version: 2,
    status: 'failed',
    body: 'Merhaba, çok uzun',
    problems: [{ code: 'too_long', text: 'SMS 3 alıcıda 160 karakteri aşıyor.' }],
  });
  show(withText(null, failed));
  expect(screen.getByText('SMS 3 alıcıda 160 karakteri aşıyor.')).toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba, çok uzun');
});

it('says that the connection was cut', async () => {
  show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => send('delta', { field: 'body', text: 'Merh' }));
  act(() => end());
  expect(await screen.findByText(/Bağlantı koptu/)).toBeInTheDocument();
});
