import Alert from '@mui/material/Alert';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Typography from '@mui/material/Typography';

import type { RefObject } from 'react';

import type { Review } from '../types/api';

/** What a person has to have seen before the approval. */
export function ReviewToAccept({
  items,
  accepted,
  box,
  onAccept,
}: {
  items: Review['to_accept'];
  accepted: boolean;
  /** The box to tick, for whoever brings the keyboard to it. */
  box: RefObject<HTMLInputElement | null>;
  onAccept: (is: boolean) => void;
}) {
  return (
    <Alert severity="warning" icon={false}>
      <Typography sx={{ fontWeight: 600 }}>Göndermeden önce görmeniz gerekenler</Typography>
      <ul style={{ margin: '4px 0 8px', paddingLeft: 20 }}>
        {items.map((item, i) => (
          <li key={i}>{item.text}</li>
        ))}
      </ul>
      <FormControlLabel
        control={
          <Checkbox
            checked={accepted}
            onChange={(e) => onAccept(e.target.checked)}
            slotProps={{ input: { ref: box } }}
          />
        }
        label="Hepsini gördüm, bu hâliyle gönderilsin"
      />
    </Alert>
  );
}
