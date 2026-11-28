import { createContext, useContext } from 'react';

export const HtmlViewEnabledContext = createContext<boolean>(true);

export function useHtmlViewEnabled(): boolean {
  return useContext(HtmlViewEnabledContext);
}
