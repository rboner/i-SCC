import Alert from '@mui/material/Alert';

import type { Reading } from '../types/api';

/** What to do when a reading gave no audience that can be used as it is. */
export function WhatCameOut({ reading, isOther }: { reading: Reading; isOther: boolean }) {
  // The others failed, and say so themselves.
  if (!reading.current && ['ready', 'needs_decision', 'no_audience'].includes(reading.outcome)) {
    return (
      <Alert severity="info" sx={{ mt: 2 }}>
        Bu arada kampanya değiştiği için okunan kitle kullanılmadı.
      </Alert>
    );
  }
  // It was of another brief, and says nothing about this one.
  if (isOther) return null;
  const said = {
    ready: undefined,
    needs_decision: undefined,
    no_audience: undefined, // the part about the audience says it, also when the page is opened later
    refused: "Claude bu brief'i okumayı reddetti. Brief'i başka sözlerle yazın.",
    unusable: "Bu brief'ten geçerli bir kural çıkmadı. Yeniden okutun ya da brief'i daha açık yazın.",
    failed:
      reading.cause === 'cut_off'
        ? 'Cevap yarıda kaldı. Yeniden okutun.'
        : "Cevap beklenen biçimde gelmedi. Yeniden okutun, yine olursa brief'i başka sözlerle yazın.",
  }[reading.outcome];
  if (!said) return null;
  return (
    <Alert severity="error" sx={{ mt: 2 }}>
      {said}
    </Alert>
  );
}
