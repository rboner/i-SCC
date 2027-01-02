import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useState } from 'react';
import { useNavigate } from 'react-router';

import { api } from '../api';
import { useAgain } from '../useAgain';
import { useLoaded } from '../useLoaded';
import { EXAMPLES, tooLong } from '../words';
import { Failure } from './Failure';

/** The brief, where a campaign begins. */
export function NewCampaign() {
  const [brief, setBrief] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const navigate = useNavigate();
  const { value: catalog, error: noCatalog, reload } = useLoaded(api.catalog, 'catalog');
  useAgain(noCatalog, reload);
  const length = tooLong(brief, catalog);

  const start = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const { id } = await api.create(brief);
      // The page of the campaign reads the brief when it opens.
      await navigate(`/kampanya/${id}`, { state: { read: true } });
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };

  return (
    <Box component="section" aria-labelledby="new">
      <Typography id="new" variant="h1" sx={{ mb: 2 }}>
        Kime ne söylemek istiyorsunuz?
      </Typography>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void start();
        }}
      >
        <TextField
          label="Brief"
          value={brief}
          onChange={(e) => setBrief(e.target.value)}
          multiline
          minRows={3}
          fullWidth
          sx={{ bgcolor: 'background.paper' }}
          error={length !== undefined}
          helperText={length}
          slotProps={{
            input: { sx: { fontSize: '1.25rem', lineHeight: 1.6 } },
            // What is typed after the click is not in the campaign.
            htmlInput: { readOnly: busy },
          }}
        />
        <Stack direction="row" sx={{ mt: 1.5, flexWrap: 'wrap', gap: 1, alignItems: 'center' }}>
          <Typography variant="body2" color="textSecondary">
            Örnekler:
          </Typography>
          {EXAMPLES.map((x) => (
            <Chip
              key={x.name}
              label={x.name}
              size="small"
              variant="outlined"
              disabled={busy}
              onClick={() => setBrief(x.brief)}
            />
          ))}
          <Button
            type="submit"
            variant="contained"
            disabled={busy || brief.trim() === '' || length !== undefined}
            sx={{ ml: 'auto' }}
          >
            Kitleyi bul
          </Button>
        </Stack>
      </form>
      <Failure error={error} />
    </Box>
  );
}
