import Typography from '@mui/material/Typography';
import { useParams } from 'react-router';

import { CampaignPage } from './CampaignPage';

/** The campaign that the address names. */
export function OneCampaign() {
  const id = Number(useParams().id);
  if (!Number.isInteger(id) || id < 1) return <Typography>Böyle bir kampanya yok.</Typography>;
  // With a key, so that nothing of one campaign is left on the page of another.
  return <CampaignPage key={id} id={id} />;
}
