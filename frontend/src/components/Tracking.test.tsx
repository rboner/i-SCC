import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

import type { ChannelProgress, Progress } from '../types/api';
import { Tracking } from './Tracking';

const channel = (rest: Partial<ChannelProgress>): ChannelProgress => ({
  planned: 10,
  states: { sent: 4, queued: 6 },
  per_second: 1.5,
  failing: 0,
  maybe_delivered: 0,
  oldest_due_seconds: 0,
  ...rest,
});
const progress = (status: Progress['status'], sms: Partial<ChannelProgress>): Progress => ({
  id: 1,
  status,
  at: '2026-12-30T10:00:00Z',
  // The API names both channels, also when a campaign goes out by one.
  channels: { sms: channel(sms), email: channel({ planned: 0, states: {}, per_second: 0 }) },
});

let answers: (() => Promise<Response>)[];
const asked = vi.fn();

beforeEach(() => {
  vi.useFakeTimers();
  asked.mockClear();
  vi.stubGlobal('fetch', (_: string, { signal }: { signal: AbortSignal }) => {
    asked();
    const next = answers.shift();
    // Who has nothing to say is silent until the question is given up.
    return next
      ? next()
      : new Promise<Response>((_, fail) => signal.addEventListener('abort', () => fail(new Error('given up'))));
  });
});
afterEach(() => vi.useRealTimers());

const says = (p: Progress) => () => Promise.resolve(Response.json(p));
const lost = () => Promise.reject(new TypeError('no connection'));
const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

it('asks every second, and stops when the campaign has ended', async () => {
  const onEnd = vi.fn(() => Promise.resolve());
  answers = [says(progress('sending', {})), says(progress('completed', { states: { sent: 9, failed: 1 } }))];
  render(<Tracking id={1} ended={false} focus={false} onEnd={onEnd} />);
  await pass(0);
  expect(screen.getByRole('progressbar', { name: 'SMS gönderimi' })).toHaveAttribute('aria-valuenow', '4');
  expect(screen.queryByRole('progressbar', { name: 'E-posta gönderimi' })).not.toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'SMS' })).toBeInTheDocument();
  expect(screen.getByText('4 / 10')).toBeInTheDocument();
  expect(screen.getByText('Saniyede 1,5 mesaj')).toBeInTheDocument();
  // Nothing was given up, and no answer was lost.
  expect(screen.queryByText(/Gitmeyenler saklandı|cevabı kayboldu/)).not.toBeInTheDocument();
  expect(onEnd).not.toHaveBeenCalled();
  await pass(1000);
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
  expect(screen.queryByText(/^Saniyede/)).not.toBeInTheDocument();
  expect(screen.getByText('1 kabul edilmedi')).toBeInTheDocument();
  expect(onEnd).toHaveBeenCalledTimes(1);
  await pass(10_000);
  expect(asked).toHaveBeenCalledTimes(2);
});

it('goes on asking, less often, while there is something that can be sent again', async () => {
  const onEnd = vi.fn(() => Promise.resolve());
  const dead = progress('completed', { states: { sent: 8, dead: 2 } });
  answers = [
    says(dead),
    says(dead),
    says(progress('sending', { states: { sent: 8, queued: 2 } })),
    says(progress('completed', { states: { sent: 10 } })),
  ];
  render(<Tracking id={1} ended={false} focus={false} onEnd={onEnd} />);
  await pass(0);
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
  await pass(4999);
  expect(asked).toHaveBeenCalledTimes(1);
  await pass(1);
  expect(asked).toHaveBeenCalledTimes(2);
  expect(onEnd).toHaveBeenCalledTimes(1);
  await pass(5000);
  expect(screen.getByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
  await pass(1000);
  expect(onEnd).toHaveBeenCalledTimes(2);
  await pass(20_000);
  expect(asked).toHaveBeenCalledTimes(4);
});

it('does not ask again before it has an answer', async () => {
  answers = [];
  render(<Tracking id={1} ended={false} focus={false} onEnd={() => Promise.resolve()} />);
  await pass(4999);
  expect(asked).toHaveBeenCalledTimes(1);
});

it('keeps the numbers when the connection is lost, says of when they are, and goes on', async () => {
  answers = [says(progress('sending', {})), lost, says(progress('sending', { states: { sent: 7, queued: 3 } }))];
  render(<Tracking id={1} ended={false} focus={false} onEnd={() => Promise.resolve()} />);
  await pass(1000);
  expect(screen.getByRole('alert')).toHaveTextContent(/Sunucuya ulaşılamıyor.*saatinden/);
  expect(screen.getByRole('alert')).toHaveTextContent('Gönderim bu sayfaya bağlı değil, sürüyor olabilir.');
  expect(screen.getByText('4 gönderildi')).toBeInTheDocument();
  await pass(1000);
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  expect(screen.getByText('7 gönderildi')).toBeInTheDocument();
});

it('says that the connection is lost when a server is there and does not answer', async () => {
  answers = [says(progress('sending', {}))];
  render(<Tracking id={1} ended={false} focus={false} onEnd={() => Promise.resolve()} />);
  await pass(1000 + 4999);
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  await pass(1);
  expect(screen.getByRole('alert')).toHaveTextContent(/Sunucuya ulaşılamıyor.*saatinden/);
  expect(asked).toHaveBeenCalledTimes(2);
  await pass(1000);
  expect(asked).toHaveBeenCalledTimes(3);
});

it('names the command for messages that nobody asks for, after two minutes', async () => {
  answers = [
    says(progress('sending', { oldest_due_seconds: 120 })),
    says(progress('sending', { oldest_due_seconds: 185 })),
  ];
  render(<Tracking id={7} ended={false} focus={false} onEnd={() => Promise.resolve()} />);
  await pass(0);
  expect(screen.queryByText(/dakikadır bekliyor/)).not.toBeInTheDocument();
  await pass(1000);
  expect(screen.getByText(/En eski mesaj 3 dakikadır bekliyor/)).toHaveTextContent('make republish-overdue CAMPAIGN=7');
});

it('says in words what the provider does', async () => {
  answers = [
    says(
      progress('sending', {
        paused_until: '2026-12-30T10:00:12Z',
        failing: 3,
        states: { sent: 1, dead: 2, queued: 7 },
        maybe_delivered: 2,
      }),
    ),
  ];
  render(<Tracking id={1} ended={false} focus={false} onEnd={() => Promise.resolve()} />);
  await pass(0);
  expect(screen.getByText('Sağlayıcı ara verilmesini istedi, 12 saniye sonra sürecek.')).toBeInTheDocument();
  expect(screen.getByText(/son on saniyede 3 mesaja hata verdi/)).toBeInTheDocument();
  expect(screen.getByText('2 altı denemede gitmedi')).toBeInTheDocument();
  expect(screen.getByText(/make dlq-redrive CAMPAIGN=1/)).toBeInTheDocument();
  expect(screen.getByText(/2 mesajda sağlayıcının cevabı kayboldu/)).toBeInTheDocument();
});

it('says nothing of the last mistakes and of a break when it has ended', async () => {
  const paused_until = '2026-12-30T10:00:12Z';
  answers = [says(progress('completed', { failing: 3, paused_until, oldest_due_seconds: 300, states: { sent: 10 } }))];
  render(<Tracking id={1} ended={false} focus={false} onEnd={() => Promise.resolve()} />);
  await pass(0);
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
  expect(screen.queryByText(/mesaja hata verdi/)).not.toBeInTheDocument();
  expect(screen.queryByText(/ara verilmesini istedi/)).not.toBeInTheDocument();
  expect(screen.queryByText(/dakikadır bekliyor/)).not.toBeInTheDocument();
});

it('does not call a campaign that has ended one that is being sent, before it has an answer and without one', async () => {
  answers = [lost, says(progress('sending', {}))];
  render(<Tracking id={1} ended focus={false} onEnd={() => Promise.resolve()} />);
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
  await pass(0);
  expect(screen.getByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
  expect(screen.queryByText(/sürüyor olabilir/)).not.toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
  // What was given up can be sent again, and the answer knows better.
  await pass(1000);
  expect(screen.getByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
});
