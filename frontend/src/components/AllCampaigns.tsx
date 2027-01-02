import Box from '@mui/material/Box';
import Link from '@mui/material/Link';
import Paper from '@mui/material/Paper';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import { Link as RouterLink } from 'react-router';

import { api } from '../api';
import { useLoaded } from '../useLoaded';
import { count, day, STATUS } from '../words';
import { Failure } from './Failure';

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

/** Every campaign there is, the newest first. */
export function AllCampaigns() {
  const { value, error } = useLoaded(api.list, 'list');
  return (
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
  );
}
