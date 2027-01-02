import Container from '@mui/material/Container';
import { useRoutes } from 'react-router';

import { Header } from './components/Header';
import { routes } from './routes';

export function App() {
  const page = useRoutes(routes);
  return (
    <>
      <Header />
      <Container component="main" maxWidth="lg" sx={{ py: 4 }}>
        {page}
      </Container>
    </>
  );
}
