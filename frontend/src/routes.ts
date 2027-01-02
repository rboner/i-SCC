import type { RouteObject } from 'react-router';

import { CampaignList } from './pages/CampaignList';
import { NoSuchPage } from './pages/NoSuchPage';
import { OneCampaign } from './pages/OneCampaign';

/** Every address of the page, and what stands there. */
export const routes: RouteObject[] = [
  { path: '/', Component: CampaignList },
  { path: '/kampanya/:id', Component: OneCampaign },
  { path: '*', Component: NoSuchPage },
];
