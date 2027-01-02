import { useEffect, useRef } from 'react';

/**
 * Gives the keyboard to an element that appears in the place of the one that had
 * it. Whoever types somewhere else by then keeps it.
 */
export function useKeyboard<T extends HTMLElement>(wanted: boolean) {
  const element = useRef<T>(null);
  useEffect(() => {
    if (wanted && document.activeElement === document.body) element.current?.focus();
  }, [wanted]);
  return element;
}
