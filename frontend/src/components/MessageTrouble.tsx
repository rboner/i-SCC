import Alert from '@mui/material/Alert';

import type { Text } from '../types/api';
import type { Result } from '../types/page';
import { Failure } from './Failure';

/** Why there is no text, or why this one cannot be sent. */
export function MessageTrouble({ result, last }: { result: Result | undefined; last: Text | null }) {
  if (result?.error !== undefined) return <Failure error={result.error} />;
  const written = result?.written;
  if (written?.outcome === 'refused') {
    return (
      <Alert severity="error" sx={{ mb: 1.5 }}>
        Claude bu metni yazmayı reddetti. Brief&apos;i değiştirin ya da metni kendiniz yazın.
      </Alert>
    );
  }
  // Also when the page was opened after that.
  if (written?.outcome === 'failed' || (!written && last?.status === 'failed' && last.body === '')) {
    return (
      <Alert severity="error" sx={{ mb: 1.5 }}>
        Metin yazılamadı. Yeniden deneyin ya da kendiniz yazın.
      </Alert>
    );
  }
  if (written?.outcome === 'ready' && !written.current) {
    return (
      <Alert severity="info" sx={{ mb: 1.5 }}>
        Bu arada kampanya değiştiği için yeni metin kullanılmadı.
      </Alert>
    );
  }
  const problems = written?.outcome === 'faulty' ? written.problems : last?.status === 'failed' ? last.problems : [];
  if (problems.length === 0) return null;
  return (
    <Alert severity="error" sx={{ mb: 1.5 }}>
      Bu metin bu hâliyle gönderilemez. Düzeltip kaydedin.
      <ul style={{ margin: '4px 0 0', paddingLeft: 20 }}>
        {problems.map((p) => (
          <li key={p.code}>
            {p.text}
            {p.example && ` En uzun örnek: ${p.example}`}
          </li>
        ))}
      </ul>
    </Alert>
  );
}
