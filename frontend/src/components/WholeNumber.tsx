import TextField from '@mui/material/TextField';

import { count } from '../words';

/** A whole number up to a highest one, and undefined while the field is empty. */
export function WholeNumber({
  label,
  value,
  most,
  onChange,
}: {
  label: string;
  value: number | undefined;
  most: number | undefined;
  onChange: (n: number | undefined) => void;
}) {
  return (
    <TextField
      size="small"
      label={label}
      value={value ?? ''}
      onChange={(e) => {
        const digits = e.target.value.replace(/\D/g, '');
        onChange(digits === '' ? undefined : Math.min(Number(digits), most ?? Number.MAX_SAFE_INTEGER));
      }}
      helperText={most !== undefined && value === most ? `En çok ${count(most)}` : undefined}
      slotProps={{ htmlInput: { inputMode: 'numeric', maxLength: 9 } }}
      sx={{ width: 150 }}
    />
  );
}
