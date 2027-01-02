import Box from '@mui/material/Box';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import FormGroup from '@mui/material/FormGroup';
import Typography from '@mui/material/Typography';

import { CHANNELS } from '../api';
import type { Channel } from '../types/api';
import { CHANNEL } from '../words';

/** The channels of a campaign, each with a box. */
export function ChannelChoice({
  channels,
  onChange,
}: {
  channels: Channel[];
  onChange: (channels: Channel[]) => void;
}) {
  return (
    <Box>
      <Typography variant="h3" component="h4" id="channels">
        Kanallar
      </Typography>
      <FormGroup row role="group" aria-labelledby="channels">
        {CHANNELS.map((channel) => (
          <FormControlLabel
            key={channel}
            label={CHANNEL[channel]}
            control={
              <Checkbox
                checked={channels.includes(channel)}
                onChange={(e) =>
                  onChange(CHANNELS.filter((c) => (c === channel ? e.target.checked : channels.includes(c))))
                }
              />
            }
          />
        ))}
      </FormGroup>
    </Box>
  );
}
