import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';

import { CHANNELS } from '../api';
import type { Review } from '../types/api';
import { CHANNEL, count } from '../words';

/** How many of the audience get a message, by channel, and why the others do not. */
export function ReviewCounts({ channels }: { channels: Review['channels'] }) {
  return (
    <Table size="small" aria-label="Kanal başına kişi sayıları" sx={{ '& th, & td': { px: { xs: 0.5, sm: 2 } } }}>
      <TableHead>
        <TableRow>
          <TableCell>Kanal</TableCell>
          <TableCell align="right">Kurala uyan</TableCell>
          <TableCell align="right">Adresi yok</TableCell>
          <TableCell align="right">İzni yok</TableCell>
          <TableCell align="right">Aynı adres</TableCell>
          <TableCell align="right">Alacak</TableCell>
        </TableRow>
      </TableHead>
      <TableBody>
        {CHANNELS.map((c) => {
          const n = channels[c]?.counts;
          return (
            n && (
              <TableRow key={c}>
                <TableCell component="th" scope="row">
                  {CHANNEL[c]}
                </TableCell>
                <TableCell align="right">{count(n.matched)}</TableCell>
                <TableCell align="right">{count(n.no_address)}</TableCell>
                <TableCell align="right">{count(n.no_consent)}</TableCell>
                <TableCell align="right">{count(n.duplicate)}</TableCell>
                <TableCell align="right" sx={{ fontWeight: 600 }}>
                  {count(n.sending)}
                </TableCell>
              </TableRow>
            )
          );
        })}
      </TableBody>
    </Table>
  );
}
