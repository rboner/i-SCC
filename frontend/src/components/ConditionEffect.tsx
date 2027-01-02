import Typography from '@mui/material/Typography';

import type { Reach } from '../types/api';
import { count } from '../words';

/** How many people one condition makes a difference to. */
export function ConditionEffect({
  of,
  any,
  only,
}: {
  of: Reach['conditions'][string] | undefined;
  any: boolean;
  only: boolean;
}) {
  if (!of) return null;
  const people = `${count(of.people)} müşteri`;
  return (
    <Typography variant="body2" color="textSecondary" sx={{ mt: 0.75 }}>
      {of.note ??
        (any
          ? `Kitledeki ${people} yalnızca bu koşulla giriyor.`
          : only
            ? `${people} bu koşulun dışında kalıyor.`
            : `Bu koşul olmasa ${people} daha eklenirdi.`)}
    </Typography>
  );
}
