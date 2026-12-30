import Box from '@mui/material/Box';
import Container from '@mui/material/Container';
import Link from '@mui/material/Link';
import Typography from '@mui/material/Typography';
import { Link as RouterLink, Route, Routes, useParams } from 'react-router';

import { api } from './api';
import { CampaignList } from './pages/CampaignList';
import { CampaignPage } from './pages/CampaignPage';
import { useLoaded } from './useLoaded';

export function App() {
  const mode = useLoaded(api.mode, 'mode').value;
  return (
    <>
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
      <Container component="main" maxWidth="lg" sx={{ py: 4 }}>
        <Routes>
          <Route path="/" element={<CampaignList />} />
          <Route path="/kampanya/:id" element={<OneCampaign />} />
          <Route path="*" element={<Typography>Böyle bir sayfa yok.</Typography>} />
        </Routes>
      </Container>
    </>
  );
}

function OneCampaign() {
  const id = Number(useParams().id);
  if (!Number.isInteger(id) || id < 1) return <Typography>Böyle bir kampanya yok.</Typography>;
  // With a key, so that nothing of one campaign is left on the page of another.
  return <CampaignPage key={id} id={id} />;
}
