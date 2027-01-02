import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogContentText from '@mui/material/DialogContentText';
import DialogTitle from '@mui/material/DialogTitle';

import type { Channel } from '../types/api';
import { CHANNEL } from '../words';

/** Asks before the text of a person is written over. */
export function RewriteDialog({
  channels,
  onClose,
  onKeep,
  onRewrite,
}: {
  /** The channels whose text is at stake, and nothing while nobody is asked. */
  channels: Channel[] | undefined;
  /** Nothing is decided. */
  onClose: () => void;
  /** The texts of a person stay, and the others are written. */
  onKeep: () => void;
  onRewrite: () => void;
}) {
  return (
    <Dialog open={channels !== undefined} onClose={onClose}>
      <DialogTitle>Kendi yazdığınız metnin yerine yenisi yazılsın mı?</DialogTitle>
      <DialogContent>
        <DialogContentText>{channels?.map((c) => CHANNEL[c]).join(' ve ')} metni baştan yazılacak.</DialogContentText>
      </DialogContent>
      <DialogActions>
        <Button onClick={onKeep}>Benimki kalsın</Button>
        <Button variant="contained" onClick={onRewrite}>
          Yenisini yazdır
        </Button>
      </DialogActions>
    </Dialog>
  );
}
