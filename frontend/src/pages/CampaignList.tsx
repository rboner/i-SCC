import Stack from '@mui/material/Stack';

import { AllCampaigns } from '../components/AllCampaigns';
import { NewCampaign } from '../components/NewCampaign';

/** Every campaign, and the place where a new one begins. */
export function CampaignList() {
  return (
    <Stack spacing={5}>
      <title>Kampanyalar</title>
      <NewCampaign />
      <AllCampaigns />
    </Stack>
  );
}
