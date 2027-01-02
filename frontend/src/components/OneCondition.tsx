import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';

import type { Audience, Catalog, Condition, Reach } from '../types/api';
import { ConditionEffect } from './ConditionEffect';
import { ConditionValues } from './ConditionValues';

/** A condition in words, the field for its value, and what it makes of the audience. */
export function OneCondition({
  condition,
  audience,
  effect,
  any,
  only,
  catalog,
  onChange,
  onRemove,
}: {
  condition: Condition;
  audience: Audience;
  effect: Reach['conditions'][string] | undefined;
  /** One of several conditions is enough. */
  any: boolean;
  /** There is no other one, so it stays. */
  only: boolean;
  catalog: Catalog | undefined;
  onChange: (c: Condition) => void;
  onRemove: () => void;
}) {
  return (
    <Box>
      <Typography sx={{ mb: 1 }}>{audience.conditions[condition.id]}</Typography>
      <Stack direction="row" sx={{ gap: 1.5, flexWrap: 'wrap', alignItems: 'center' }}>
        <ConditionValues condition={condition} catalog={catalog} onChange={onChange} />
        {!only && (
          <Button size="small" color="error" onClick={onRemove}>
            Koşulu çıkar
          </Button>
        )}
      </Stack>
      <ConditionEffect of={effect} any={any} only={only} />
      {audience.warnings
        .filter((w) => w.condition_id === condition.id)
        .map((w) => (
          <Alert key={w.kind} severity="warning" role="note" icon={false} sx={{ mt: 0.5, py: 0 }}>
            {w.text}
          </Alert>
        ))}
    </Box>
  );
}
