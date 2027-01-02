import Box from '@mui/material/Box';
import LinearProgress from '@mui/material/LinearProgress';
import Typography from '@mui/material/Typography';

/** What stands there while a brief is read. */
export function ReadingProgress() {
  return (
    <Box sx={{ mt: 2 }} role="status">
      <Typography sx={{ mb: 1 }}>Brief okunuyor. Bu bir dakikayı bulabilir.</Typography>
      <LinearProgress aria-label="Brief okunuyor" />
    </Box>
  );
}
