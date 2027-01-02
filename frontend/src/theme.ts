import { trTR } from '@mui/material/locale';
import { createTheme } from '@mui/material/styles';

import type { Phrase, Role } from './types/api';

// A brief is marked with felt pens, one for each thing a phrase can be about.
// That is the one place with colour; everything around it is ink on paper.
export const PENS: Record<Role | 'open', { paper: string; ink: string }> = {
  audience: { paper: '#bfe3f2', ink: '#0a4a63' },
  offer: { paper: '#ffe58a', ink: '#5e4700' },
  tone: { paper: '#cdebc5', ink: '#22542b' },
  channel: { paper: '#e3d4f7', ink: '#4b2e83' },
  other: { paper: '#dde1e6', ink: '#3f4a57' },
  open: { paper: '#ffd3cc', ink: '#8c1d0e' },
};

export const penOf = (phrase: Phrase) => PENS[phrase.open ? 'open' : phrase.role];

// The library has words of its own, for a button that opens a list or closes a
// message.
export const theme = createTheme(
  {
    palette: {
      primary: { main: '#0b5c6b' },
      error: { main: '#8c1d0e' },
      background: { default: '#eef1f4', paper: '#ffffff' },
      text: { primary: '#17263a', secondary: '#4a5a6c' },
    },
    shape: { borderRadius: 4 },
    typography: {
      fontFamily: 'Seravek, "Gill Sans Nova", Ubuntu, Calibri, "DejaVu Sans", "Source Sans 3", sans-serif',
      h1: { fontSize: '1.9rem', fontWeight: 600, lineHeight: 1.2 },
      h2: { fontSize: '1.35rem', fontWeight: 600, lineHeight: 1.3 },
      h3: { fontSize: '1.05rem', fontWeight: 600, lineHeight: 1.4 },
      button: { textTransform: 'none', fontWeight: 600 },
    },
    components: {
      MuiButton: { defaultProps: { disableElevation: true } },
      MuiPaper: { defaultProps: { elevation: 0 } },
    },
  },
  trTR,
);
