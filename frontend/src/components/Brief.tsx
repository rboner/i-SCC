import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useEffect, useState } from 'react';

import type { Campaign, Catalog } from '../types/api';
import { UNSAVED } from '../words';
import { AnnotatedBrief } from './AnnotatedBrief';
import { BriefForm } from './BriefForm';
import { Hidden } from './Hidden';

/** The brief, to be read again or to be written anew. */
export function Brief({
  campaign,
  catalog,
  disabled,
  unsaved,
  onTyped,
  onRead,
  onSave,
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  disabled: boolean;
  /** Something below the brief is changed and not saved. */
  unsaved: boolean;
  /** Says whether another brief is written here and not read yet. */
  onTyped: (is: boolean) => void;
  onRead: () => void;
  onSave: (brief: string) => Promise<void>;
}) {
  const [editing, setEditing] = useState<string>();
  // The brief that the form began with.
  const [before, setBefore] = useState(campaign.brief);
  const [error, setError] = useState<unknown>();
  const changed = editing !== undefined && editing.trim() !== campaign.brief;
  // What stands in the form has been saved, also when the answer to that was lost.
  if (editing !== undefined && !changed && campaign.brief !== before) {
    setEditing(undefined);
    setError(undefined);
  }
  useEffect(() => {
    onTyped(changed);
    return () => onTyped(false);
  }, [onTyped, changed]);
  if (editing === undefined) {
    return (
      <>
        <Hidden component="h1">Kampanya {campaign.id}</Hidden>
        <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
        <Stack direction="row" spacing={1} sx={{ mt: 1.5, alignItems: 'center' }}>
          <Button
            size="small"
            disabled={disabled || unsaved}
            onClick={() => {
              setBefore(campaign.brief);
              setEditing(campaign.brief);
            }}
          >
            Brief&apos;i değiştir
          </Button>
          <Button
            size="small"
            variant={campaign.audience ? 'text' : 'contained'}
            disabled={disabled || unsaved}
            onClick={onRead}
          >
            {campaign.audience ? 'Yeniden okut' : 'Kitleyi bul'}
          </Button>
          {unsaved && (
            <Typography variant="body2" color="textSecondary">
              {UNSAVED}
            </Typography>
          )}
        </Stack>
      </>
    );
  }
  return (
    <BriefForm
      brief={editing}
      changed={changed}
      catalog={catalog}
      disabled={disabled}
      unsaved={unsaved}
      error={error}
      onChange={setEditing}
      onSave={() => {
        setError(undefined);
        onSave(editing).then(
          () => setEditing(undefined),
          (e: unknown) => setError(e),
        );
      }}
      onCancel={() => {
        setEditing(undefined);
        setError(undefined);
      }}
    />
  );
}
