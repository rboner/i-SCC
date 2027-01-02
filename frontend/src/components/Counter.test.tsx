import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { letters } from '../letters';
import { Counter } from './Counter';

const text = {
  sms: 160,
  subject: 80,
  first_name: '{{first_name}}',
  neutral: 'Değerli müşterimiz',
  opt_out: '\nSMS iptal: RET yaz 0000',
  store: '\n\nhttps://magaza.example',
};

describe('letters', () => {
  it('counts an SMS as the customer without a name gets it, with the line at its end', () => {
    expect(letters('sms', '', 'Merhaba {{first_name}}!', text)).toBe(
      'Merhaba Değerli müşterimiz!'.length + text.opt_out.length,
    );
  });

  it('counts the subject of an e-mail and not its text', () => {
    expect(letters('email', '{{first_name}}, size özel', 'a long text', text)).toBe(
      'Değerli müşterimiz, size özel'.length,
    );
  });

  it('counts what a person sees as one letter once', () => {
    const none = { ...text, opt_out: '' };
    expect(letters('sms', '', '🎉', none)).toBe(1);
    // An "ş" that a keyboard wrote as an "s" and a mark.
    expect(letters('sms', '', 's\u0327', none)).toBe(1);
  });
});

it('says when a text is too long, and not one letter before', () => {
  const room = text.sms - text.opt_out.length;
  const { rerender } = render(<Counter channel="sms" subject="" body={'a'.repeat(room)} text={text} />);
  expect(screen.getByText('SMS 160 / 160 karakter')).toBeInTheDocument();
  rerender(<Counter channel="sms" subject="" body={'a'.repeat(room + 1)} text={text} />);
  expect(screen.getByText('SMS 161 / 160 karakter, çok uzun')).toBeInTheDocument();
});
