import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';

import type { Catalog } from '../types/api';
import { tooLong, UNSAVED } from '../words';
import { Failure } from './Failure';

/** Another brief in the place of the one there is. */
export function BriefForm({
  brief,
  changed,
  catalog,
  disabled,
  unsaved,
  error,
  onChange,
  onSave,
  onCancel,
}: {
  brief: string;
  /** It is another one than the campaign has. */
  changed: boolean;
  catalog: Catalog | undefined;
  disabled: boolean;
  /** Something below the brief is changed and not saved. */
  unsaved: boolean;
  /** Why it could not be saved. */
  error: unknown;
  onChange: (brief: string) => void;
  onSave: () => void;
  onCancel: () => void;
}) {
  const length = tooLong(brief, catalog);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSave();
      }}
    >
      <TextField
        label="Brief"
        value={brief}
        onChange={(e) => onChange(e.target.value)}
        multiline
        minRows={2}
        fullWidth
        autoFocus
        sx={{ bgcolor: 'background.paper' }}
        error={length !== undefined}
        helperText={length ?? 'Başka bir brief, kitleyi ve metinleri baştan başlatır.'}
        slotProps={{
          input: { sx: { fontSize: '1.25rem', lineHeight: 1.6 } },
          // What is typed while the brief is read would be gone with this form.
          htmlInput: { readOnly: disabled },
        }}
      />
      <Failure error={error} />
      <Stack direction="row" spacing={1} sx={{ mt: 1.5, alignItems: 'center' }}>
        <Button
          type="submit"
          variant="contained"
          disabled={disabled || unsaved || brief.trim() === '' || !changed || length !== undefined}
        >
          Kitleyi bul
        </Button>
        <Button disabled={disabled} onClick={onCancel}>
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
