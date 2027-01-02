import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';

/** Who a campaign went to, in words. */
export function SentAudience({ rule }: { rule: string }) {
  return (
    <Box component="section" aria-labelledby="who">
      <Typography variant="h2" id="who" sx={{ mb: 1 }}>
        Kitle
      </Typography>
      <Typography sx={{ whiteSpace: 'pre-line' }}>{rule}</Typography>
    </Box>
  );
}
