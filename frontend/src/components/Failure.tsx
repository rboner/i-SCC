import Alert from '@mui/material/Alert';

import { explain } from '../words';

/** What went wrong, and nothing while there is no error. */
export function Failure({ error, onClose }: { error: unknown; onClose?: () => void }) {
  if (error === undefined) return null;
  const { title, details } = explain(error);
  return (
    <Alert severity="error" onClose={onClose} sx={{ my: 2 }}>
      {title}
      {details.length > 0 && (
        <ul style={{ margin: '4px 0 0', paddingLeft: 20 }}>
          {details.map((d) => (
            <li key={d}>{d}</li>
          ))}
        </ul>
      )}
    </Alert>
  );
}
