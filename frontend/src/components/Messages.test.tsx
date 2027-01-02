import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

import type { Campaign, Catalog, Channel, Text } from '../types/api';
import { Messages } from './Messages';

const catalog: Catalog = {
  values: {},
  brief: 2000,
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
// The API names a text as the last one only when it is not the current one.
const withText = (current: Text | null, last: Text | null = null): Campaign => ({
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
/** Whether the page is told that something is typed and not saved. */
const onTyped = vi.fn();
/** What the last text was saved as. */
let stored: unknown;
/** The version that a saved text gets. */
let becomes: number;
/** What the API has against a text that is saved. */
let faults: string[];
/** The API says that another page has the text written. */
let writing: boolean;

beforeEach(() => {
  asked.mockClear();
  onTyped.mockClear();
  stored = undefined;
  becomes = 2;
  faults = [];
  writing = false;
  vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
    asked(`${init?.method ?? 'GET'} ${path}`);
    if (init?.method === 'PUT') {
      if (faults.length > 0) {
        const body = { error: 'x', code: 'faulty_text', problems: faults };
        return Promise.resolve(Response.json(body, { status: 422 }));
      }
      stored = JSON.parse(init.body as string);
      return Promise.resolve(Response.json({ version: becomes }));
    }
    if (writing) return Promise.resolve(Response.json({ error: 'x', code: 'writing' }, { status: 409 }));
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

afterEach(() => vi.useRealTimers());

const show = (campaign: Campaign, onChange = vi.fn(() => Promise.resolve()), waits = false) => {
  const page = render(
    <Messages
      campaign={campaign}
      channels={['sms']}
      waits={waits}
      typedIn={[]}
      catalog={catalog}
      onTyped={onTyped}
      onChange={onChange}
    />,
  );
  return {
    onChange,
    unmount: page.unmount,
    again: (next: Campaign) =>
      page.rerender(
        <Messages
          campaign={next}
          channels={['sms']}
          waits={false}
          typedIn={[]}
          catalog={catalog}
          onTyped={onTyped}
          onChange={onChange}
        />,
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
  act(() => send('final', { outcome: 'ready', version: 1, current: true, subject: '', body: 'Merhaba', problems: [] }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(written({ body: 'Merhaba {{first_name}}, kısa' })));
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}, kısa');
  expect(screen.getByText(/Merhaba Ayşe, kısa/)).toBeInTheDocument();
  // The reason was there for a moment while it was written. It stays with the
  // text, and goes when another one is asked for.
  expect(screen.getByText(/Bu metin yeniden yazıldı\. Nedeni: SMS çok uzun\./)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  expect(screen.queryByText(/yeniden yazıldı/)).not.toBeInTheDocument();
});

it.each([
  ['came too late', { version: 2, outcome: 'ready', current: false }, ['SMS çok uzun.'], /yeni metin kullanılmadı/],
  ['is still wrong', { outcome: 'faulty', current: true }, ['SMS çok uzun.'], /bu hâliyle gönderilemez/],
  ['was written once', { outcome: 'ready', current: true }, [], /Merhaba Ayşe/],
])('does not say why a text was written again when it %s', async (_, ended, reasons, says) => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const { again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  if (reasons.length > 0) act(() => send('repair', { reasons }));
  act(() => send('final', { version: 1, subject: '', body: 'Merhaba', problems, ...ended }));
  act(() => end());
  again(withText(written({})));
  expect(await screen.findByText(says)).toBeInTheDocument();
  expect(screen.queryByText(/yeniden yazıldı/)).not.toBeInTheDocument();
});

/** Has a text written that comes after some repairs, and shows it. */
const rewritten = async (...repairs: string[]) => {
  const { again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  repairs.forEach((why) => act(() => send('repair', { reasons: [why] })));
  act(() => send('final', { version: 1, outcome: 'ready', current: true, subject: '', body: 'Merhaba', problems: [] }));
  act(() => end());
  again(withText(written({ version: 1 })));
  expect(await screen.findByText(/yeniden yazıldı/)).toBeInTheDocument();
  return again;
};

it('does not say it of a text that another page has saved since', async () => {
  const again = await rewritten('SMS çok uzun.');
  again(withText(written({ version: 2, origin: 'human', body: 'Elle yazıldı' })));
  expect(screen.getByText('sizin metniniz')).toBeInTheDocument();
  expect(screen.queryByText(/yeniden yazıldı/)).not.toBeInTheDocument();
});

it('does not call a text wrong that another page has saved since', async () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const { again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => send('final', { version: 1, outcome: 'faulty', current: true, subject: '', body: 'uzun', problems }));
  act(() => end());
  again(withText(null, written({ status: 'failed', body: 'uzun', problems })));
  expect(await screen.findByText(/bu hâliyle gönderilemez/)).toBeInTheDocument();
  again(withText(written({ version: 2, origin: 'human', body: 'Elle yazıldı' })));
  expect(await screen.findByText('sizin metniniz')).toBeInTheDocument();
  expect(screen.queryByText(/bu hâliyle gönderilemez/)).not.toBeInTheDocument();
});

it('says every reason, when there was more than one', async () => {
  await rewritten('SMS çok uzun.', 'Cevap yarım kaldı.');
  expect(screen.getByText(/Nedeni: SMS çok uzun\. Cevap yarım kaldı\./)).toBeInTheDocument();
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
  expect(screen.queryByRole('textbox', { name: 'Konu' })).not.toBeInTheDocument();
  expect(screen.queryByText(/bir önceki metin gönderilir|ücretlenir|Henüz metin yok/)).not.toBeInTheDocument();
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

it('forgets that once the text is there', async () => {
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => end());
  expect(await screen.findByText(/Bağlantı koptu/)).toBeInTheDocument();
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  // It went on on the server, and is still being written, or has already been.
  again(withText(null, written({ version: 2, status: 'generating', body: '' })));
  expect(screen.queryByText(/Bağlantı koptu/)).not.toBeInTheDocument();
  again(withText(written({ version: 2 })));
  expect(screen.queryByText(/Bağlantı koptu/)).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  act(() => end());
  expect(await screen.findByText(/Bağlantı koptu/)).toBeInTheDocument();
  again(withText(written({ version: 3 })));
  expect(screen.queryByText(/Bağlantı koptu/)).not.toBeInTheDocument();
});

it('forgets that another page has the text written once it is there', async () => {
  writing = true;
  const { again } = show(withText(written({})));
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  expect(await screen.findByText(/zaten yazılıyor/)).toBeInTheDocument();
  again(withText(written({}), written({ version: 2, status: 'generating', body: '' })));
  again(withText(written({ version: 2 })));
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toBeInTheDocument();
  expect(screen.queryByText(/zaten yazılıyor/)).not.toBeInTheDocument();
});

it('asks every two seconds for a text that is written elsewhere, and not before it has an answer', async () => {
  vi.useFakeTimers();
  let answer = () => {};
  const onChange = vi.fn(() => new Promise<void>((done) => (answer = done)));
  show(withText(null, written({ status: 'generating', body: '' })), onChange);
  const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  await pass(1999);
  expect(onChange).not.toHaveBeenCalled();
  await pass(6000);
  expect(onChange).toHaveBeenCalledTimes(1);
  answer();
  await pass(2000);
  expect(onChange).toHaveBeenCalledTimes(2);
});

it('saves what a person writes, and gives the keyboard back', async () => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  expect(screen.queryByRole('button', { name: 'Metni kaydet' })).not.toBeInTheDocument();
  await userEvent.type(box(), ', selam');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  expect(asked).toHaveBeenCalledWith('PUT /api/campaigns/1/content/sms');
  expect(stored).toEqual({ body: 'Merhaba {{first_name}}, selam' });
  await waitFor(() => expect(onChange).toHaveBeenCalledTimes(1));
  again(withText(written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}, selam' })));
  expect(screen.getByText('sizin metniniz')).toBeInTheDocument();
  expect(box()).toHaveFocus();
});

it('says what is wrong with a text it does not save, and keeps what was typed', async () => {
  faults = ['Metin en uzun adla 172 karakter, bir SMS 160.'];
  const { onChange } = show(withText(written({})));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), ', selam');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  expect(await screen.findByText(/en uzun adla 172 karakter/)).toBeInTheDocument();
  expect(screen.getByRole('alert')).toHaveTextContent('Bu metin bu hâliyle gönderilemez.');
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}, selam');
  expect(onChange).not.toHaveBeenCalled();
  // What is said about it goes with it.
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(screen.queryByText(/172 karakter/)).not.toBeInTheDocument();
});

it('takes no letters while a text is saved', async () => {
  let loaded = () => {};
  const { again } = show(
    withText(written({})),
    vi.fn(() => new Promise<void>((done) => (loaded = done))),
  );
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), ', selam');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  for (const name of ['Metni kaydet', 'Vazgeç']) expect(screen.getByRole('button', { name })).toBeDisabled();
  await userEvent.type(box(), ' ek');
  expect(box()).toHaveValue('Merhaba {{first_name}}, selam');
  again(withText(written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}, selam' })));
  loaded();
  await userEvent.type(box(), ' ek');
  expect(box()).toHaveValue('Merhaba {{first_name}}, selam ek');
});

it('says that a text came too late, after the change that it was too late for', async () => {
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  again({ ...withText(null), version: 3 });
  act(() =>
    send('final', { outcome: 'ready', version: 1, current: false, subject: '', body: 'Merhaba', problems: [] }),
  );
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  expect(await screen.findByText(/yeni metin kullanılmadı/)).toBeInTheDocument();
});

it('says that a text came too late for one that was saved meanwhile', async () => {
  const { again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() =>
    send('final', { version: 1, outcome: 'ready', current: false, subject: '', body: 'Merhaba', problems: [] }),
  );
  act(() => end());
  again(withText(written({ version: 2, origin: 'human', body: 'Elle yazıldı' })));
  expect(await screen.findByText(/yeni metin kullanılmadı/)).toBeInTheDocument();
});

it('goes back to the text as it was', async () => {
  show(withText(written({})));
  const box = screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box, ', selam');
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(box).toHaveValue('Merhaba {{first_name}}');
  expect(screen.queryByRole('button', { name: 'Metni kaydet' })).not.toBeInTheDocument();
});

it('can be written by hand before there is a text', async () => {
  show(withText(null));
  expect(screen.getByText(/Henüz metin yok/)).toBeInTheDocument();
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), 'Merhaba');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  expect(stored).toEqual({ body: 'Merhaba' });
});

it('says that a text could not be written, also to who comes later', () => {
  show(withText(null, written({ status: 'failed', body: '' })));
  expect(screen.getByText(/Metin yazılamadı/)).toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('');
});

it('leaves out a text that failed for another audience', () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  show(withText(null, written({ status: 'failed', stale: true, body: 'eski metin', problems })));
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('');
  expect(screen.queryByText('SMS çok uzun.')).not.toBeInTheDocument();
});

it('forgets the problems of a text once there is a good one from somewhere else', async () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => send('final', { outcome: 'faulty', version: 1, current: true, subject: '', body: 'eski', problems }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(null, written({ status: 'failed', body: 'eski', problems })));
  expect(await screen.findByText('SMS çok uzun.')).toBeInTheDocument();
  again(withText(written({ version: 2, origin: 'human', body: 'kısa' })));
  expect(screen.queryByText('SMS çok uzun.')).not.toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('kısa');
});

it('keeps what is typed into a text that failed, also when the audience is another one', async () => {
  const failed = written({ status: 'failed', body: 'eski', problems: [{ code: 'too_long', text: 'SMS çok uzun.' }] });
  const { again } = show(withText(null, failed));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), ', düzeltildi');
  again({ ...withText(null, { ...failed, stale: true }), version: 3 });
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('eski, düzeltildi');
  expect(screen.getByText('SMS çok uzun.')).toBeInTheDocument();
  // It stays while somebody takes letters back, and goes when they give it up.
  const box = screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box, '{Backspace>12/}');
  expect(box).toHaveValue('eski');
  await userEvent.type(box, '!');
  expect(box).toHaveValue('eski!');
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('');
  // What is written in its place is another text.
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), 'Yeni');
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Yeni');
});

it('lets a text be written next to one that failed for another audience', async () => {
  const failed = written({ version: 2, status: 'failed', stale: true, body: 'eski metin' });
  const page = show(withText(null, failed));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), 'Merhaba');
  expect(box()).toHaveValue('Merhaba');
  page.unmount();
  show(withText(written({ stale: true }), failed));
  await userEvent.type(box(), ', selam');
  expect(box()).toHaveValue('Merhaba {{first_name}}, selam');
});

it('says what became of a text whose connection was lost, next to an older one', async () => {
  const old = written({ version: 5, stale: true });
  const { again } = show(withText(old));
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  act(() => end());
  expect(await screen.findByText(/Bağlantı koptu/)).toBeInTheDocument();
  again(withText(old));
  expect(screen.getByText(/Bağlantı koptu/)).toBeInTheDocument();
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  again(withText(old, written({ version: 6, status: 'failed', body: 'uzun', problems })));
  expect(screen.getByText('SMS çok uzun.')).toBeInTheDocument();
  expect(screen.queryByText(/Bağlantı koptu/)).not.toBeInTheDocument();
});

it('keeps what is written by hand when the audience of a failed text comes back', async () => {
  const failed = written({ status: 'failed', body: 'eski' });
  const { again } = show(withText(null, { ...failed, stale: true }));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), 'Merhaba');
  again({ ...withText(null, failed), version: 3 });
  expect(box()).toHaveValue('Merhaba');
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(box()).toHaveValue('eski');
});

it('keeps what is typed when another tab saves a text, and can give it up without a change too', async () => {
  const { again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  again(withText(written({ version: 2, origin: 'human', body: 'Öbür sekmeden' })));
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  await userEvent.type(box(), '{Backspace}');
  expect(box()).toHaveValue('Merhaba {{first_name}}');
  // It can take the place of the other one as it is.
  expect(screen.getByRole('button', { name: 'Metni kaydet' })).toBeEnabled();
  // What is sent is not what stands here, so the page waits for a decision.
  expect(screen.getByText(/başka bir metni var/)).toBeInTheDocument();
  expect(onTyped).toHaveBeenLastCalledWith('sms', true);
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(box()).toHaveValue('Öbür sekmeden');
  expect(onTyped).toHaveBeenLastCalledWith('sms', false);
  expect(screen.queryByText(/başka bir metni var/)).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Vazgeç' })).not.toBeInTheDocument();
});

it('does not show the text of another tab while the own one is saved', async () => {
  becomes = 3;
  let loaded = () => {};
  const { again } = show(
    withText(written({})),
    vi.fn(() => new Promise<void>((done) => (loaded = done))),
  );
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  again(withText(written({ version: 2, origin: 'human', body: 'Öbür sekmeden' })));
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await userEvent.type(box(), ' ek');
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  again(withText(written({ version: 3, origin: 'human', body: 'Merhaba {{first_name}}!' })));
  loaded();
  await waitFor(() => expect(screen.queryByText(/başka bir metni var/)).not.toBeInTheDocument());
  await userEvent.type(box(), '?');
  expect(box()).toHaveValue('Merhaba {{first_name}}!?');
});

it('does not show the text of another tab that comes while the own one is on its way', async () => {
  let answer: (response: Response) => void = () => undefined;
  const slow = new Promise<Response>((done) => (answer = done));
  const others = fetch;
  vi.stubGlobal('fetch', (path: string, init?: RequestInit) => (init?.method === 'PUT' ? slow : others(path, init)));
  let loaded = () => {};
  const onChange = vi.fn(() => new Promise<void>((done) => (loaded = done)));
  const { again } = show(withText(written({})), onChange);
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  again(withText(written({ version: 2, origin: 'human', body: 'Öbür sekmeden' })));
  answer(Response.json({ version: 3 }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  again(withText(written({ version: 3, origin: 'human', body: 'Merhaba {{first_name}}!' })));
  loaded();
  await waitFor(() => expect(screen.queryByText(/başka bir metni var/)).not.toBeInTheDocument());
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
});

it('leaves the keyboard where it is when another tab writes over a text that was saved here', async () => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}!' })));
  expect(box()).toHaveFocus();
  // A letter that is taken back is no change of the version that was saved.
  await userEvent.type(box(), 'x{Backspace}');
  again(withText(written({ version: 3, origin: 'human', body: 'Öbür sekmeden' })));
  expect(box()).toHaveValue('Öbür sekmeden');
  expect(box()).not.toHaveFocus();
});

it('leaves the keyboard where it is when a text that was saved here comes back after a failed call', async () => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  const mine = written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}!' });
  again(withText(mine));
  expect(box()).toHaveFocus();
  again(withText(mine, written({ version: 3, status: 'generating', body: '' })));
  expect(screen.queryByRole('textbox', { name: 'SMS metni' })).not.toBeInTheDocument();
  again(withText(mine, written({ version: 3, status: 'failed', body: '' })));
  expect(box()).not.toHaveFocus();
});

it('leaves the keyboard where it is when a text that was saved here comes back after a failed one', async () => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  const mine = written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}!' });
  again(withText(mine));
  // The other tab has it written anew, which fails, and then saves another rule.
  const failed = written({ version: 3, status: 'failed', body: 'uzun' });
  again(withText(mine, failed));
  expect(box()).toHaveValue('uzun');
  again({ ...withText(mine, { ...failed, stale: true }), version: 3 });
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  expect(box()).not.toHaveFocus();
});

it.each([
  ['a letter more', '?', 'Merhaba {{first_name}}!?'],
  ['a letter taken back', '{Backspace}', 'Merhaba {{first_name}}'],
])('keeps what is typed after a save that could not be loaded: %s', async (_, typed, want) => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  await waitFor(() => expect(screen.getByRole('button', { name: 'Metni kaydet' })).toBeEnabled());
  await userEvent.type(box(), typed);
  again(withText(written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}!' })));
  expect(box()).toHaveValue(want);
  expect(screen.getByRole('button', { name: 'Metni kaydet' })).toBeEnabled();
});

it('can put the own text back over the one of another tab', async () => {
  becomes = 3;
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  again(withText(written({ version: 2, origin: 'human', body: 'Öbür sekmeden' })));
  await userEvent.type(box(), '{Backspace}');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  expect(stored).toEqual({ body: 'Merhaba {{first_name}}' });
});

it('does not take an empty field for a change after an earlier save', async () => {
  becomes = 1;
  const { onChange, again } = show(withText(null));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), 'Merhaba');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(written({ version: 1, origin: 'human', body: 'Merhaba' })));
  await userEvent.type(box(), 'x{Backspace}');
  // Another brief, and its audience, from the other tab.
  again({ ...withText(null), version: 5 });
  expect(box()).toHaveValue('');
  expect(screen.queryByRole('button', { name: 'Vazgeç' })).not.toBeInTheDocument();
  await userEvent.type(box(), 'x{Backspace}');
  expect(screen.queryByRole('button', { name: 'Vazgeç' })).not.toBeInTheDocument();
});

it('forgets a save once the campaign is loaded with it, also when something was typed after it', async () => {
  becomes = 1;
  const { onChange, again } = show(withText(null));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), 'Merhaba');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  await waitFor(() => expect(screen.getByRole('button', { name: 'Metni kaydet' })).toBeEnabled());
  await userEvent.type(box(), '!');
  again(withText(written({ version: 1, origin: 'human', body: 'Merhaba' })));
  expect(box()).toHaveValue('Merhaba!');
  // Another brief, and its audience, from the other tab. There is no text to put this one in the place of.
  again({ ...withText(null), version: 5 });
  await userEvent.clear(box());
  expect(screen.queryByRole('button', { name: 'Vazgeç' })).not.toBeInTheDocument();
});

it.each(['Benimki kalsın', '{Escape}'])(
  'keeps a letter taken back after a save when the text is not written anew: %s',
  async (answer) => {
    const { onChange, again } = show(withText(written({})));
    const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
    await userEvent.type(box(), '!');
    await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
    await waitFor(() => expect(onChange).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByRole('button', { name: 'Metni kaydet' })).toBeEnabled());
    await userEvent.type(box(), '{Backspace}');
    await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
    const mine = await screen.findByRole('button', { name: 'Benimki kalsın' });
    await (answer === '{Escape}' ? userEvent.keyboard(answer) : userEvent.click(mine));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    again(withText(written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}!' })));
    expect(box()).toHaveValue('Merhaba {{first_name}}');
  },
);

it('lets go of what was given up after a save that could not be loaded', async () => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  await waitFor(() => expect(screen.getByRole('button', { name: 'Metni kaydet' })).toBeEnabled());
  await userEvent.type(box(), '{Backspace}');
  // What is saved is another text, so this one is not.
  expect(onTyped).toHaveBeenLastCalledWith('sms', true);
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(onTyped).toHaveBeenLastCalledWith('sms', false);
  again(withText(written({ version: 2, origin: 'human', body: 'Merhaba {{first_name}}!' })));
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  // It was on a button that is gone.
  expect(box()).toHaveFocus();
  expect(screen.queryByRole('button', { name: 'Vazgeç' })).not.toBeInTheDocument();
});

it('shows the warnings of the present offer next to a text that is held', async () => {
  const warnings = [{ code: 'not_in_offer', value: '%20', text: 'Metinde var ama teklifte yok: %20' }];
  const failed = written({ status: 'failed', body: 'Size %20', warnings });
  const { again } = show(withText(null, failed));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
  again({ ...withText(null, { ...failed, stale: true, warnings: [] }), version: 3 });
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Size %20!');
  expect(screen.queryByText('Metinde var ama teklifte yok: %20')).not.toBeInTheDocument();
});

it('forgets a refused call when the text of another page is there at once', async () => {
  writing = true;
  const { again } = show(withText(written({})));
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  expect(await screen.findByText(/zaten yazılıyor/)).toBeInTheDocument();
  again(withText(written({ version: 2 })));
  expect(screen.queryByText(/zaten yazılıyor/)).not.toBeInTheDocument();
});

it('shows the problems of a newer failed text and not an older refusal', async () => {
  writing = true;
  const { again } = show(withText(written({})));
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  expect(await screen.findByText(/zaten yazılıyor/)).toBeInTheDocument();
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  again(withText(written({}), written({ version: 2, status: 'failed', body: 'uzun', problems })));
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('uzun');
  expect(screen.getByText('SMS çok uzun.')).toBeInTheDocument();
  expect(screen.queryByText(/zaten yazılıyor/)).not.toBeInTheDocument();
});

it('says that a new text was not used because somebody wrote another one meanwhile', async () => {
  const { onChange, again } = show(withText(written({ stale: true })));
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  act(() => send('final', { outcome: 'ready', version: 2, current: false, subject: '', body: 'Geç', problems: [] }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(written({ version: 3, origin: 'human', body: 'Öbür sekmeden' })));
  expect(await screen.findByText(/yeni metin kullanılmadı/)).toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Öbür sekmeden');
});

it('says that a new text was not used also when the one before it had failed', async () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const { onChange, again } = show(withText(null, written({ status: 'failed', body: 'uzun', problems })));
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  act(() => send('final', { outcome: 'ready', version: 2, current: false, subject: '', body: 'Geç', problems: [] }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again({ ...withText(null, written({ version: 2, stale: true, body: 'Geç' })), version: 3 });
  expect(await screen.findByText(/yeni metin kullanılmadı/)).toBeInTheDocument();
});

it('says that a new text was not used also when a newer one failed for another audience', async () => {
  const { onChange, again } = show(withText(written({ stale: true })));
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  act(() => send('final', { outcome: 'ready', version: 2, current: false, subject: '', body: 'Geç', problems: [] }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  const failed = written({ version: 3, status: 'failed', stale: true, body: 'uzun' });
  again({ ...withText(written({ stale: true }), failed), version: 3 });
  expect(await screen.findByText(/yeni metin kullanılmadı/)).toBeInTheDocument();
});

it('names the longest example of what is wrong with a text', () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.', example: 'Abdurrahman Gazi' }];
  show(withText(null, written({ status: 'failed', body: 'uzun', problems })));
  expect(screen.getByText(/SMS çok uzun\. En uzun örnek: Abdurrahman Gazi/)).toBeInTheDocument();
});

it('says what is wrong with a newer text, and not that one before it was not used', async () => {
  const { onChange, again } = show(withText(written({ stale: true })));
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  act(() => send('final', { outcome: 'ready', version: 2, current: false, subject: '', body: 'Geç', problems: [] }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  again(withText(written({ stale: true }), written({ version: 3, status: 'failed', body: 'uzun', problems })));
  expect(await screen.findByText('SMS çok uzun.')).toBeInTheDocument();
  expect(screen.queryByText(/yeni metin kullanılmadı/)).not.toBeInTheDocument();
});

it('shows the problems of the newer failed text and not those of the call', async () => {
  const because = (text: string) => [{ code: 'x', text }];
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  const old = { body: 'eski', problems: because('SMS çok uzun.') };
  act(() => send('final', { outcome: 'faulty', version: 1, current: false, subject: '', ...old }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(null, written({ status: 'failed', ...old })));
  again(withText(null, written({ version: 2, status: 'failed', body: 'öbür', problems: because('Bağlantı var.') })));
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('öbür');
  expect(screen.getByText('Bağlantı var.')).toBeInTheDocument();
  expect(screen.queryByText('SMS çok uzun.')).not.toBeInTheDocument();
});

it('does not show the problems of a failed text above one written by hand', async () => {
  const failed = written({ status: 'failed', body: 'eski', problems: [{ code: 'too_long', text: 'SMS çok uzun.' }] });
  const { again } = show(withText(null, { ...failed, stale: true }));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), 'Merhaba');
  again({ ...withText(null, failed), version: 3 });
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba');
  expect(screen.queryByText('SMS çok uzun.')).not.toBeInTheDocument();
  expect(screen.queryByText(/Henüz metin yok/)).not.toBeInTheDocument();
});

it('shows the warnings of the present offer once nothing is typed any more', async () => {
  const { again } = show(withText(written({})));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
  const warnings = [{ code: 'x', value: '', text: 'Teklifte %10 var.' }];
  again({ ...withText(written({ stale: true, warnings })), version: 3 });
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '{Backspace}');
  expect(screen.getByText('Teklifte %10 var.')).toBeInTheDocument();
  expect(screen.getByText(/başka bir kitle ya da teklif için yazıldı/)).toBeInTheDocument();
});

it('keeps what is typed while another tab has the text written', async () => {
  const { again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  again(withText(written({}), written({ version: 2, status: 'generating', body: '' })));
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  again(withText(written({ version: 2, body: 'Öbür sekmeden' })));
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  expect(screen.getByText(/başka bir metni var/)).toBeInTheDocument();
});

it('does not keep a text that failed because something was typed into it once', async () => {
  const failed = written({ status: 'failed', body: 'eski' });
  const { again } = show(withText(null, failed));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), 'x{Backspace}');
  again({ ...withText(null, { ...failed, stale: true }), version: 3 });
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('');
});

it('shows the new text after somebody had typed into the old one and had it written anew', async () => {
  let loaded = () => {};
  const onChange = vi.fn(() => new Promise<void>((done) => (loaded = done)));
  const { again } = show(withText(written({})), onChange);
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Yenisini yazdır' }));
  expect(screen.queryByText('model yazdı')).not.toBeInTheDocument();
  act(() =>
    send('final', { outcome: 'ready', version: 2, current: true, subject: '', body: 'Yeni metin', problems: [] }),
  );
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  // The new text is here before the writing is over on the page.
  again(withText(written({ version: 2, body: 'Yeni metin' })));
  loaded();
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('Yeni metin');
});

it('shows the new text in the place of one that was held', async () => {
  const { onChange, again } = show(withText(written({})));
  const box = () => screen.getByRole('textbox', { name: 'SMS metni' });
  await userEvent.type(box(), '!');
  again(withText(written({ version: 2, origin: 'human', body: 'Öbür sekmeden' })));
  expect(box()).toHaveValue('Merhaba {{first_name}}!');
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Yenisini yazdır' }));
  act(() =>
    send('final', { outcome: 'ready', version: 3, current: true, subject: '', body: 'Yeni metin', problems: [] }),
  );
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(written({ version: 3, body: 'Yeni metin' })));
  await waitFor(() => expect(box()).toHaveValue('Yeni metin'));
  expect(screen.queryByRole('button', { name: 'Vazgeç' })).not.toBeInTheDocument();
});

it('does not take an older good text for an answer to a call that failed', async () => {
  const { again } = show(withText(written({ version: 5, stale: true })));
  await userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  act(() =>
    send('final', { outcome: 'refused', version: 6, current: true, subject: '', body: '', problems: [], refused: 'x' }),
  );
  act(() => end());
  expect(await screen.findByText(/Claude bu metni yazmayı reddetti/)).toBeInTheDocument();
  again(withText(written({ version: 5, stale: true })));
  expect(screen.getByText(/Claude bu metni yazmayı reddetti/)).toBeInTheDocument();
});

it('says which text would be sent while a newer one cannot be', () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const failed = written({ version: 2, status: 'failed', body: 'uzun', problems });
  const page = show(withText(written({}), failed));
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('uzun');
  expect(screen.getByText(/bir önceki metin gönderilir/)).toBeInTheDocument();
  page.unmount();
  show(withText(null, failed));
  expect(screen.queryByText(/bir önceki metin gönderilir/)).not.toBeInTheDocument();
});

it('says that Claude did not want to write a text, and leaves room for one', async () => {
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() =>
    send('final', { outcome: 'refused', version: 1, current: true, subject: '', body: '', problems: [], refused: 'x' }),
  );
  act(() => end());
  expect(await screen.findByText(/Claude bu metni yazmayı reddetti/)).toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('');
  // The campaign only knows that there is no text, and not why.
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  again(withText(null, written({ status: 'failed', body: '' })));
  expect(screen.getByText(/Claude bu metni yazmayı reddetti/)).toBeInTheDocument();
});

it('forgets the problems of a text once the audience is another one', async () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => send('final', { outcome: 'faulty', version: 1, current: true, subject: '', body: 'eski', problems }));
  act(() => end());
  await waitFor(() => expect(onChange).toHaveBeenCalled());
  const failed = written({ status: 'failed', body: 'eski', problems });
  again(withText(null, failed));
  expect(await screen.findByText('SMS çok uzun.')).toBeInTheDocument();
  again({ ...withText(null, { ...failed, stale: true }), version: 3 });
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('');
  expect(screen.queryByText('SMS çok uzun.')).not.toBeInTheDocument();
});

it('has no text written anew while a phrase waits', () => {
  show(withText(written({})), undefined, true);
  expect(screen.getByRole('button', { name: 'Yeniden yazdır' })).toBeDisabled();
  expect(screen.getByText('Önce karar bekleyen ifadeye karar verin.')).toBeInTheDocument();
});

it('keeps the text of a person, and has the other ones written all the same', async () => {
  const both = (texts: Campaign['texts']) => {
    asked.mockClear();
    const page = render(
      <Messages
        campaign={{ ...withText(null), texts }}
        channels={['sms', 'email']}
        waits={false}
        typedIn={[]}
        catalog={catalog}
        onTyped={onTyped}
        onChange={() => Promise.resolve()}
      />,
    );
    return page.unmount;
  };
  const mine = { sms: { current: written({ origin: 'human', stale: true }), last: null } };
  const leave = both(mine);
  const ask = () => userEvent.click(screen.getByRole('button', { name: 'Eksik ve eski metinleri yazdır' }));
  await ask();
  // Only the one that is at stake.
  expect(screen.getByText('SMS metni baştan yazılacak.')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Benimki kalsın' }));
  expect(asked.mock.calls).toEqual([['POST /api/campaigns/1/content/email/generate']]);
  leave();
  both(mine);
  await ask();
  // Whoever only closes the question has said nothing.
  await userEvent.keyboard('{Escape}');
  expect(asked).not.toHaveBeenCalled();
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  await ask();
  await userEvent.click(screen.getByRole('button', { name: 'Yenisini yazdır' }));
  expect(asked.mock.calls.map(([call]) => String(call)).sort()).toEqual([
    'POST /api/campaigns/1/content/email/generate',
    'POST /api/campaigns/1/content/sms/generate',
  ]);
});

it('asks before it throws away what was typed and not saved', async () => {
  show(withText(written({})));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), ' ekim');
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  expect(asked).not.toHaveBeenCalled();
  await userEvent.click(await screen.findByRole('button', { name: 'Benimki kalsın' }));
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}} ekim');
});

it.each([
  ['there is none yet', { current: null, last: null }, /Henüz metin yok/],
  [
    'a newer one failed',
    {
      current: written({ channel: 'email', subject: 'Eski', body: 'Eski' }),
      last: written({ channel: 'email', version: 2, status: 'failed', subject: 'Yeni', body: 'Yeni' }),
    },
    /bir önceki metin gönderilir/,
  ],
])('says of a text whose channel was taken out only that: %s', async (_, email, before) => {
  const page = (channels: Channel[], typedIn: Channel[]) => (
    <Messages
      campaign={{ ...withText(written({})), texts: { email } }}
      channels={channels}
      waits={false}
      typedIn={typedIn}
      catalog={catalog}
      onTyped={onTyped}
      onChange={() => Promise.resolve()}
    />
  );
  const { rerender } = render(page(['sms', 'email'], []));
  const part = () => within(screen.getByRole('region', { name: 'E-posta' }));
  expect(part().getByText(before)).toBeInTheDocument();
  await userEvent.type(part().getByRole('textbox', { name: 'E-posta metni' }), '!');
  rerender(page(['sms'], ['email']));
  expect(part().getByText(/artık bu kanaldan gönderilmiyor/)).toBeInTheDocument();
  expect(part().queryByText(before)).not.toBeInTheDocument();
});

it('says what the text that is saved costs, and not of one that is being typed', async () => {
  show(withText(written({ parts: 2 })));
  expect(screen.getByText('2 SMS olarak ücretlenir')).toBeInTheDocument();
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
  expect(screen.queryByText(/olarak ücretlenir/)).not.toBeInTheDocument();
});

it('shows an e-mail with its subject while it is written, and saves another subject', async () => {
  const page = (texts: Campaign['texts']) => (
    <Messages
      campaign={{ ...withText(null), texts }}
      channels={['email']}
      waits={false}
      typedIn={[]}
      catalog={catalog}
      onTyped={onTyped}
      onChange={() => Promise.resolve()}
    />
  );
  const { rerender } = render(page({}));
  expect(screen.getByRole('heading', { name: 'E-posta' })).toBeInTheDocument();
  expect(screen.getByText(/Henüz metin yok/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Yeniden yazdır' })).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  expect(await screen.findByText('E-posta metni yazılıyor')).toBeInTheDocument();
  act(() => send('delta', { field: 'subject', text: 'Yeni sezon' }));
  expect(await screen.findByText('Yeni sezon')).toBeInTheDocument();
  act(() =>
    send('final', {
      outcome: 'ready',
      version: 1,
      current: true,
      subject: 'Yeni sezon',
      body: 'Merhaba',
      problems: [],
    }),
  );
  act(() => end());
  rerender(
    page({ email: { current: written({ channel: 'email', subject: 'Yeni sezon', body: 'Merhaba' }), last: null } }),
  );
  const subject = await screen.findByRole('textbox', { name: 'Konu' });
  await userEvent.type(subject, ' geldi');
  await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
  await waitFor(() => expect(stored).toEqual({ subject: 'Yeni sezon geldi', body: 'Merhaba' }));
});

it('saves nothing when nothing was changed, and shows the subject with a name', async () => {
  const mail = written({ channel: 'email', subject: '{{first_name}}, merhaba', stale: true });
  const campaign: Campaign = { ...withText(null), texts: { email: { current: mail, last: null } } };
  render(
    <Messages
      campaign={campaign}
      channels={['email']}
      waits={false}
      typedIn={[]}
      catalog={catalog}
      onTyped={vi.fn()}
      onChange={() => Promise.resolve()}
    />,
  );
  const part = within(screen.getByRole('region', { name: 'E-posta' }));
  expect(part.getByText('Ayşe, merhaba')).toBeInTheDocument();
  await userEvent.type(part.getByRole('textbox', { name: 'Konu' }), '{Enter}');
  expect(asked).not.toHaveBeenCalled();
});

it('says above a text what is not right with it, until somebody types', async () => {
  const warnings = [
    { code: 'not_in_offer', value: '%50', text: 'Metinde var ama teklifte yok: %50' },
    { code: 'phone_number', value: '444 1 234', text: 'Metinde telefon numarası var: 444 1 234' },
  ];
  show(withText(written({ warnings })));
  const list = () => screen.queryByRole('list', { name: 'SMS: dikkat edilecekler' });
  const box = screen.getByRole('textbox', { name: 'SMS metni' });
  expect(within(list() as HTMLElement).getAllByRole('listitem')).toHaveLength(2);
  expect((list() as HTMLElement).compareDocumentPosition(box)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  // It stands there from the beginning, and is not called out.
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  await userEvent.type(box, ' ekim');
  expect(list()).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(list()).toBeInTheDocument();
});
