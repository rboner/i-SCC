import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

import type { Campaign, Catalog, Text } from '../types/api';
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
/** What the last text was saved as. */
let stored: unknown;
/** What the API has against a text that is saved. */
let faults: string[];
/** The API says that another page has the text written. */
let writing: boolean;

beforeEach(() => {
  asked.mockClear();
  stored = undefined;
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
      return Promise.resolve(Response.json({}));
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
      catalog={catalog}
      onTyped={vi.fn()}
      onChange={onChange}
    />,
  );
  return {
    onChange,
    again: (next: Campaign) =>
      page.rerender(
        <Messages
          campaign={next}
          channels={['sms']}
          waits={false}
          catalog={catalog}
          onTyped={vi.fn()}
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
  act(() => send('final', { version: 1, outcome: 'ready', current: true, subject: '', body: 'Merhaba', problems: [] }));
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
  expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}, selam');
  expect(onChange).not.toHaveBeenCalled();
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
    send('final', { version: 1, outcome: 'ready', current: false, subject: '', body: 'Merhaba', problems: [] }),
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

it('forgets the problems of a text once the audience is another one', async () => {
  const problems = [{ code: 'too_long', text: 'SMS çok uzun.' }];
  const { onChange, again } = show(withText(null));
  await userEvent.click(screen.getByRole('button', { name: 'Metinleri yazdır' }));
  act(() => send('final', { version: 1, outcome: 'faulty', current: true, subject: '', body: 'eski', problems }));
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

it('asks before it throws away what was typed and not saved', async () => {
  show(withText(written({})));
  await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), ' ekim');
  await userEvent.click(screen.getByRole('button', { name: 'Yeniden yazdır' }));
  expect(asked).not.toHaveBeenCalled();
  await userEvent.click(await screen.findByRole('button', { name: 'Benimki kalsın' }));
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}} ekim');
});

it('saves nothing when nothing was changed, and shows the subject with a name', async () => {
  const mail = written({ channel: 'email', subject: '{{first_name}}, merhaba', stale: true });
  const campaign: Campaign = { ...withText(null), texts: { email: { current: mail, last: mail } } };
  render(
    <Messages
      campaign={campaign}
      channels={['email']}
      waits={false}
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
