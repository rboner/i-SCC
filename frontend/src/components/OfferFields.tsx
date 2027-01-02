import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';

import type { Offer } from '../types/api';

/** What is offered, with its code and its last day. */
export function OfferFields({ offer, onChange }: { offer: Offer; onChange: (offer: Offer) => void }) {
  return (
    <Box>
      <Typography variant="h3" component="h4" sx={{ mb: 1 }}>
        Teklif
      </Typography>
      <Box sx={{ display: 'grid', gap: 1.5, gridTemplateColumns: { xs: '1fr', sm: '2fr 1fr 1fr' } }}>
        <TextField
          size="small"
          label="İndirim"
          value={offer.discount}
          onChange={(e) => onChange({ ...offer, discount: e.target.value })}
        />
        <TextField
          size="small"
          label="Kod"
          value={offer.code}
          onChange={(e) => onChange({ ...offer, code: e.target.value })}
        />
        <TextField
          size="small"
          label="Son gün"
          value={offer.ends}
          onChange={(e) => onChange({ ...offer, ends: e.target.value })}
        />
      </Box>
    </Box>
  );
}
