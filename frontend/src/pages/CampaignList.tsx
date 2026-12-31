import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Chip from '@mui/material/Chip';
import Link from '@mui/material/Link';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useState } from 'react';
import { Link as RouterLink, useNavigate } from 'react-router';

import { api } from '../api';
import { Failure } from '../components/Failure';
import { useLoaded } from '../useLoaded';
import { count, day, EXAMPLES, STATUS, tooLong } from '../words';

// As many as the API lists.
const LISTED = 100;

// The whole brief is a click away, and one long brief must not hide the others.
// A word may be cut anywhere, so on a phone nothing but the width holds the
// column open.
const THREE_LINES = {
  minWidth: 220,
  display: '-webkit-box',
  WebkitBoxOrient: 'vertical',
  WebkitLineClamp: 3,
  overflow: 'hidden',
  overflowWrap: 'anywhere',
};

/** Every campaign, and the place where a new one begins. */
export function CampaignList() {
  const { value, error } = useLoaded(api.list, 'list');
  return (
    <Stack spacing={5}>
      <title>Kampanyalar</title>
      <NewCampaign />
      <Box component="section" aria-labelledby="all">
        <Typography id="all" variant="h2" sx={{ mb: 2 }}>
          {value?.campaigns.length === LISTED ? `En yeni ${count(LISTED)} kampanya` : 'Bütün kampanyalar'}
        </Typography>
        <Failure error={error} />
        {value?.campaigns.length === 0 && (
          <Typography color="textSecondary">Henüz kampanya yok. Yukarıya ilk brief&apos;i yazın.</Typography>
        )}
        {value && value.campaigns.length > 0 && (
          <TableContainer component={Paper}>
            <Table>
              <TableHead>
                <TableRow>
                  <TableCell>Brief</TableCell>
                  <TableCell>Durum</TableCell>
                  <TableCell align="right">Mesaj</TableCell>
                  <TableCell>Açıldı</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {value.campaigns.map((c) => (
                  <TableRow key={c.id} hover>
                    <TableCell sx={{ maxWidth: 520 }}>
                      <Link component={RouterLink} to={`/kampanya/${c.id}`} underline="hover" sx={THREE_LINES}>
                        {c.brief}
                      </Link>
                    </TableCell>
                    <TableCell>{STATUS[c.status]}</TableCell>
                    <TableCell align="right">{c.status === 'draft' ? '' : count(c.planned)}</TableCell>
                    <TableCell sx={{ whiteSpace: 'nowrap' }}>{day(c.created_at)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>
        )}
      </Box>
    </Stack>
  );
}

function NewCampaign() {
  const [brief, setBrief] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const navigate = useNavigate();
  const { value: catalog } = useLoaded(api.catalog, 'catalog');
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
          slotProps={{ input: { sx: { fontSize: '1.25rem', lineHeight: 1.6 } } }}
        />
        <Stack direction="row" sx={{ mt: 1.5, flexWrap: 'wrap', gap: 1, alignItems: 'center' }}>
          <Typography variant="body2" color="textSecondary">
            Örnekler:
          </Typography>
          {EXAMPLES.map((x) => (
            <Chip key={x.name} label={x.name} size="small" variant="outlined" onClick={() => setBrief(x.brief)} />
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
