import Alert from '@mui/material/Alert';

import { AnnotatedBrief } from '../components/AnnotatedBrief';
import { Hidden } from '../components/Hidden';
import { SentAudience } from '../components/SentAudience';
import { SentMessages } from '../components/SentMessages';
import { Tracking } from '../components/Tracking';
import type { Campaign, Catalog } from '../types/api';

/** A campaign that was approved: its brief, how far it has come, and what it was. */
export function SentCampaign({
  campaign,
  catalog,
  approved,
  onEnd,
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  /** It was approved while this page was open: from its own preview, from another one, or nobody knows. */
  approved: 'here' | 'elsewhere' | 'meanwhile' | undefined;
  onEnd: () => Promise<void>;
}) {
  return (
    <>
      <Hidden component="h1">Kampanya {campaign.id}</Hidden>
      <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
      {approved === 'elsewhere' && (
        <Alert severity="warning">
          Bu kampanya başka bir önizlemeden onaylandı. Giden mesajlar sizin gördüğünüzden farklı olabilir.
        </Alert>
      )}
      {approved === 'meanwhile' && (
        <Alert severity="warning">
          Bu kampanya bu arada onaylandı. Kaydetmediğiniz değişiklikler gönderilmedi. Giden kural ve metinler aşağıda.
        </Alert>
      )}
      <Tracking id={campaign.id} ended={campaign.status === 'completed'} focus={approved !== undefined} onEnd={onEnd} />
      <SentAudience rule={campaign.rule} />
      <SentMessages campaign={campaign} catalog={catalog} />
    </>
  );
}
