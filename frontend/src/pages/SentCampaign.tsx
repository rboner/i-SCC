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
  /** It was approved on this page, just now. */
  approved: boolean;
  onEnd: () => Promise<void>;
}) {
  return (
    <>
      <Hidden component="h1">Kampanya {campaign.id}</Hidden>
      <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
      <Tracking id={campaign.id} focus={approved} onEnd={onEnd} />
      <SentAudience rule={campaign.rule} />
      <SentMessages campaign={campaign} catalog={catalog} />
    </>
  );
}
