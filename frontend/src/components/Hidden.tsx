import Typography, { type TypographyProps } from '@mui/material/Typography';

/** Words for whoever listens to the page. They take no place on it. */
export function Hidden({ component = 'span', ...rest }: TypographyProps & { component?: 'span' | 'h1' }) {
  return (
    <Typography
      component={component}
      sx={{ position: 'absolute', width: '1px', height: '1px', overflow: 'hidden', clipPath: 'inset(50%)' }}
      {...rest}
    />
  );
}
