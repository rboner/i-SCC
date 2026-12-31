import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useEffect, useState } from 'react';

import type { Campaign, Catalog } from '../api';
import { tooLong, UNSAVED } from '../words';
import { AnnotatedBrief } from './AnnotatedBrief';
import { Failure } from './Failure';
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
  const [error, setError] = useState<unknown>();
  const changed = editing !== undefined && editing.trim() !== campaign.brief;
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
          <Button size="small" disabled={disabled || unsaved} onClick={() => setEditing(campaign.brief)}>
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
  const length = tooLong(editing, catalog);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        setError(undefined);
        onSave(editing).then(
          () => setEditing(undefined),
          (e: unknown) => setError(e),
        );
      }}
    >
      <TextField
        label="Brief"
        value={editing}
        onChange={(e) => setEditing(e.target.value)}
        multiline
        minRows={2}
        fullWidth
        autoFocus
        sx={{ bgcolor: 'background.paper' }}
        error={length !== undefined}
        helperText={length ?? 'Başka bir brief, kitleyi ve metinleri baştan başlatır.'}
        slotProps={{ input: { sx: { fontSize: '1.25rem', lineHeight: 1.6 } } }}
      />
      <Failure error={error} />
      <Stack direction="row" spacing={1} sx={{ mt: 1.5, alignItems: 'center' }}>
        <Button
          type="submit"
          variant="contained"
          disabled={disabled || unsaved || editing.trim() === '' || !changed || length !== undefined}
        >
          Kitleyi bul
        </Button>
        <Button disabled={disabled} onClick={() => setEditing(undefined)}>
          Vazgeç
        </Button>
        {unsaved && (
          <Typography variant="body2" color="textSecondary">
            {UNSAVED}
          </Typography>
        )}
      </Stack>
    </form>
  );
}
