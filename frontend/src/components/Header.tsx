import Box from '@mui/material/Box';
import Container from '@mui/material/Container';
import Link from '@mui/material/Link';
import Typography from '@mui/material/Typography';
import { Link as RouterLink } from 'react-router';

import { api } from '../api';
import { useLoaded } from '../useLoaded';

/** The way back to the list, and whether it is Claude who answers. */
export function Header() {
  const mode = useLoaded(api.mode, 'mode').value;
  return (
    <Box component="header" sx={{ bgcolor: 'text.primary', color: 'common.white' }}>
      <Container maxWidth="lg" sx={{ display: 'flex', alignItems: 'baseline', gap: 3, py: 1.5, flexWrap: 'wrap' }}>
        <Link
          component={RouterLink}
          to="/"
          color="inherit"
          underline="hover"
          sx={{ fontSize: '1.1rem', fontWeight: 600 }}
        >
          Kampanyalar
        </Link>
        {mode && (
          <Typography variant="body2" sx={{ ml: 'auto' }}>
            {mode.llm_mode === 'mock'
              ? 'Deneme modu: Claude yerine küçük bir taklit cevap veriyor'
              : "Brief'leri Claude okuyor, metinleri Claude yazıyor"}
          </Typography>
        )}
      </Container>
    </Box>
  );
}
