import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useEffect, useState } from 'react';

import { api, mayHaveChanged } from '../api';
import type { Catalog, Channel, Text } from '../types/api';
import { useKeyboard } from '../useKeyboard';
import { CHANNEL } from '../words';
import { Counter } from './Counter';
import { Failure } from './Failure';
import { Preview } from './Preview';

/** A text to correct, or to write. */
export function Editor({
  campaign,
  channel,
  text,
  focus,
  catalog,
  isGone,
  outdated,
  onTyped,
  onEdit,
  onGivenUp,
  onSaved,
  onUncertain,
}: {
  campaign: number;
  channel: Channel;
  text: Pick<Text, 'subject' | 'body' | 'parts' | 'warnings'>;
  /** Takes the keyboard when it appears, if nobody has it. */
  focus: boolean;
  catalog: Catalog | undefined;
  /** The campaign no longer goes out by this channel. The server takes no text for it. */
  isGone: boolean;
  /** The campaign has another text by now. This one can take its place as it is, or be given up. */
  outdated: boolean;
  onTyped: (channel: Channel, is: boolean) => void;
  /** A letter was typed or taken back. */
  onEdit: () => void;
  /** What was typed is thrown away. */
  onGivenUp: () => void;
  /** Loads the new version, and is over when it is here. */
  onSaved: (version: number) => Promise<void>;
  /** The campaign can be another one by now, approved or with this text, and the page has to show that. */
  onUncertain: () => Promise<void>;
}) {
  const [subject, setSubject] = useState(text.subject);
  const [body, setBody] = useState(text.body);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const field = useKeyboard<HTMLTextAreaElement>(focus);
  const changed = subject !== text.subject || body !== text.body;
  useEffect(() => {
    onTyped(channel, changed || outdated);
    return () => onTyped(channel, false);
  }, [onTyped, channel, changed, outdated]);

  const save = async () => {
    setSaving(true);
    setError(undefined);
    try {
      const { version } = await api.setText(campaign, channel, subject, body);
      await onSaved(version);
    } catch (e) {
      setError(e);
      if (mayHaveChanged(e)) await onUncertain();
    }
    setSaving(false);
  };

  // Until the new version is here: it takes the place of this form, and what
  // is typed in the meantime would be gone.
  const slotProps = { htmlInput: { readOnly: saving } };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        // Enter sends a form without a button as well, and a text that is
        // saved is one that a person wrote, for the audience as it is now.
        if ((changed || outdated) && !saving) void save();
      }}
    >
      {/* They are about the text that is saved, and say nothing about one that is being typed. */}
      {text.warnings.length > 0 && !changed && (
        <Alert severity="warning" role="note" sx={{ mb: 2 }}>
          <Box component="ul" sx={{ m: 0, pl: 2 }} aria-label={`${CHANNEL[channel]}: dikkat edilecekler`}>
            {text.warnings.map((w) => (
              <li key={w.code + w.value}>{w.text}</li>
            ))}
          </Box>
        </Alert>
      )}
      {channel === 'email' && (
        <TextField
          label="Konu"
          value={subject}
          onChange={(e) => {
            setSubject(e.target.value);
            onEdit();
          }}
          fullWidth
          size="small"
          slotProps={slotProps}
          sx={{ mb: 2 }}
        />
      )}
      <TextField
        label={channel === 'sms' ? 'SMS metni' : 'E-posta metni'}
        value={body}
        onChange={(e) => {
          setBody(e.target.value);
          onEdit();
        }}
        fullWidth
        multiline
        minRows={4}
        inputRef={field}
        slotProps={slotProps}
      />
      <Stack direction="row" sx={{ mt: 1, alignItems: 'center', gap: 2, flexWrap: 'wrap' }}>
        <Counter channel={channel} subject={subject} body={body} text={catalog?.text} />
        {text.parts !== undefined && !changed && (
          <Typography variant="body2" color="textSecondary">
            {text.parts} SMS olarak ücretlenir
          </Typography>
        )}
        {(changed || outdated) && (
          <Stack direction="row" spacing={1} sx={{ ml: 'auto' }}>
            <Button
              size="small"
              disabled={saving}
              onClick={() => {
                setSubject(text.subject);
                setBody(text.body);
                setError(undefined);
                onGivenUp();
              }}
            >
              Vazgeç
            </Button>
            <Button type="submit" variant="outlined" size="small" disabled={saving || isGone}>
              Metni kaydet
            </Button>
          </Stack>
        )}
      </Stack>
      {catalog && <Preview channel={channel} subject={subject} body={body} text={catalog.text} />}
      <Failure error={error} />
    </form>
  );
}
