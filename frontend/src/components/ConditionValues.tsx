import Autocomplete from '@mui/material/Autocomplete';
import TextField from '@mui/material/TextField';

import type { Catalog, Condition } from '../types/api';
import { WholeNumber } from './WholeNumber';

/** The value of a condition, in the field that fits it. */
export function ConditionValues({
  condition,
  catalog,
  onChange,
}: {
  condition: Condition;
  catalog: Catalog | undefined;
  onChange: (c: Condition) => void;
}) {
  if (condition.type === 'attribute') {
    return (
      <Autocomplete
        multiple
        size="small"
        options={catalog?.values[condition.field ?? ''] ?? []}
        value={condition.values ?? []}
        onChange={(_, values) => onChange({ ...condition, values })}
        renderInput={(params) => <TextField {...params} label="Değerler" />}
        noOptionsText="Başka değer yok"
        sx={{ minWidth: 280, flexGrow: 1, maxWidth: 480 }}
      />
    );
  }
  if (condition.type === 'number') {
    return (
      <WholeNumber
        label={condition.field === 'age' ? 'Yaş' : 'Tutar (TL)'}
        value={condition.value}
        most={condition.field === 'age' ? catalog?.most.age : undefined}
        onChange={(value) => onChange({ ...condition, value })}
      />
    );
  }
  return (
    <>
      <WholeNumber
        label="Son kaç gün"
        value={condition.within_days}
        most={catalog?.most.within_days}
        onChange={(within_days) => onChange({ ...condition, within_days, window_assumed: undefined })}
      />
      {'min_count' in condition && (
        <WholeNumber
          label="En az kaç kez"
          value={condition.min_count}
          most={catalog?.most.min_count}
          onChange={(min_count) => onChange({ ...condition, min_count })}
        />
      )}
    </>
  );
}
