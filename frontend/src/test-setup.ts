import '@testing-library/jest-dom/vitest';
import { cleanup, configure } from '@testing-library/react';
import { afterEach } from 'vitest';

// How long a test waits for something to appear. The library gives up after
// one second, which a busy machine needs for the first page of a file alone:
// a test then failed that had nothing to do with what was wrong.
configure({ asyncUtilTimeout: 10_000 });

afterEach(cleanup);
